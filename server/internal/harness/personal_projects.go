package harness

import (
	"context"
	"database/sql"
	"slices"
	"strings"

	"github.com/differentialmanifold/jagent-harness/server/internal/store"
)

func (s *Server) ownedProjects(ctx context.Context, owner, agent string) ([]session, error) {
	rows, err := s.db.QueryContext(ctx, sessionsSQL+" WHERE s.owner=$1 AND ($2='*' OR p.agent=$2) AND NOT EXISTS(SELECT 1 FROM harness_conversations c WHERE c.owner=s.owner AND c.id=s.id) ORDER BY s.updated_at DESC,s.id", owner, agent)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []session{}
	for rows.Next() {
		ss, err := scanSession(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, ss)
	}
	return out, rows.Err()
}

// Full plans and evidence are available through tasks.list.

func (s *Server) projectAction(ctx context.Context, owner string, j job, p agentProfile, a obj) (any, error) {
	projects, err := s.ownedProjects(ctx, owner, p.ID)
	if err != nil {
		return nil, err
	}
	action := str(a, "action")
	if action == "list" {
		return projects, nil
	}
	if action == "open" {
		pid, workspace := str(a, "projectId"), str(a, "workspacePath")
		target := str(a, "deviceId")
		if target != "" && p.ID != primaryAgentID && target != p.Device {
			return nil, invalid("Select this Agent's assigned device")
		}
		device := target
		if device == "" {
			device = p.Device
		}
		fresh, _ := a["newSession"].(bool)
		for _, ss := range projects {
			if pid != "" && ss.Project == pid || pid == "" && workspace != "" && ss.Workspace == workspace && ss.Device == device {
				if target != "" && target != ss.Device {
					return nil, invalid("Device and projectId disagree")
				}
				device = ss.Device
				if workspace != "" && ss.Workspace != workspace {
					return nil, invalid("Workspace and projectId disagree")
				}
				if !fresh {
					return ss, nil
				}
				pid = ss.Project
				break
			}
		}
		if pid != "" && !slices.ContainsFunc(projects, func(ss session) bool { return ss.Project == pid }) {
			return nil, sql.ErrNoRows
		}
		if device == "" {
			return nil, invalid("Choose an available device for this project")
		}
		return s.newProjectSession(ctx, owner, p.ID, sessionOptions{ProjectID: pid, ProjectName: str(a, "projectName"), Title: str(a, "title"), DeviceID: device, WorkspacePath: workspace})
	}
	id := str(a, "sessionId")
	i := slices.IndexFunc(projects, func(ss session) bool { return ss.ID == id })
	if i < 0 {
		return nil, invalid("Select an owned Project session")
	}
	ss := projects[i]
	switch action {
	case "attach_images":
		images, err := resolveImages(ctx, s.db, owner, id, stringsFrom(a["attachmentIds"]))
		if err != nil {
			return nil, err
		}
		if len(images) == 0 {
			return nil, invalid("Select at least one attachment")
		}
		_, err = s.db.ExecContext(ctx, "INSERT INTO harness_selected_images(owner,run,images) VALUES($1,$2,$3) ON CONFLICT(owner,run) DO UPDATE SET images=excluded.images", owner, j.Request.Run, jsonString(images))
		return obj{"attached": len(images)}, err
	case "inspect":
		rows, err := s.messageExcerpts(ctx, owner, id, str(a, "query"), str(a, "beforeMessageId"))
		return obj{"session": ss, "messages": rows}, err
	case "send":
		text := str(a, "text")
		if strings.TrimSpace(text) == "" {
			return nil, invalid("text is required")
		}
		grants, err := s.planResources(ctx, owner, ss, a)
		if err != nil {
			return nil, err
		}
		run := store.Secret("run_")
		task := str(a, "taskId")
		modelID := str(a, "modelId")
		images, files, err := resolveAttachments(ctx, s.db, owner, j.Request.Session, stringsFrom(a["attachmentIds"]))
		if err != nil {
			return nil, err
		}
		vision, explicit := a["requiresVision"].(bool)
		if !explicit {
			vision = len(images) > 0
		}
		if modelID == "" && !vision {
			modelID = j.Request.Model
		}
		modelID, err = s.imageModel(ctx, owner, modelID, vision)
		if err != nil {
			return nil, err
		}
		readOnly, _ := a["readOnly"].(bool)
		next, err := s.enqueueRun(ctx, owner, submission{Session: id, Run: run, Model: modelID, Messages: []input{{Role: "user", Content: text, Images: images, Files: files}}}, "", func(tx *sql.Tx) error {
			if err := saveSelection(ctx, tx, owner, ss, grants); err != nil {
				return err
			}
			if err := linkTask(ctx, tx, owner, p.ID, task, run, id, false); err != nil {
				return err
			}
			// Serialize reservations across projects sharing this Runner and workspace.
			if _, err := tx.ExecContext(ctx, "UPDATE harness_devices SET hidden=hidden WHERE owner=$1 AND id=$2", owner, ss.Device); err != nil {
				return err
			}
			var busy bool
			err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM harness_delegations d JOIN harness_runs r ON r.id=d.run AND r.owner=d.owner JOIN harness_sessions s ON s.id=r.session AND s.owner=r.owner JOIN harness_projects p ON p.id=s.project AND p.owner=s.owner WHERE d.owner=$1 AND p.device_id=$2 AND p.workspace=$3 AND (NOT d.read_only OR NOT $4))`, owner, ss.Device, ss.Workspace, readOnly).Scan(&busy)
			if err != nil {
				return err
			}
			if busy {
				return fail(409, "WORKSPACE_BUSY", "A write is active in this workspace")
			}
			if err := inheritReply(ctx, tx, owner, j.Request.Run, run); err != nil {
				return err
			}
			if err := linkWork(ctx, tx, owner, j.Request.Session, j.Request.Run, run); err != nil {
				return err
			}
			_, err = tx.ExecContext(ctx, "INSERT INTO harness_delegations(owner,run,agent,conversation,task,read_only) VALUES($1,$2,$3,$4,$5,$6)", owner, run, p.ID, j.Request.Session, task, readOnly)
			return err
		})
		if err != nil {
			return nil, err
		}
		s.startJob(owner, next)
		return obj{"accepted": true, "sessionId": id, "runId": run, "resources": grants}, nil
	case "steer", "stop":
		run := str(a, "runId")
		target, err := getJob(ctx, s.db, owner, run)
		if err != nil || target.Request.Session != id {
			return nil, invalid("Run does not belong to this Project")
		}
		if action == "stop" {
			return obj{"accepted": true}, s.stopRun(ctx, owner, run)
		}
		images, files, err := resolveAttachments(ctx, s.db, owner, j.Request.Session, stringsFrom(a["attachmentIds"]))
		if err != nil {
			return nil, err
		}
		return s.addInput(ctx, owner, run, store.Secret("input_"), str(a, "text"), images, files)
	}
	return nil, invalid("Unsupported Project action")
}
