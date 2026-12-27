package harness

import (
	"context"
	"database/sql"
	"slices"
	"strings"

	"github.com/differentialmanifold/jagent-harness/server/internal/store"
)

func (s *Server) agentAction(ctx context.Context, owner string, j job, a obj) (any, error) {
	action := str(a, "action")
	if action == "discover" {
		profiles, err := s.agents(ctx, owner)
		if err != nil {
			return nil, err
		}
		out := []obj{}
		var current string
		for _, p := range profiles {
			if p.Retired {
				continue
			}
			if p.ID == j.Agent {
				current = p.Device
			}
			out = append(out, obj{"id": p.ID, "name": p.Name, "description": p.Description, "enabled": p.Enabled, "deviceId": p.Device})
		}
		devices, err := s.devices(ctx, owner, false)
		if err != nil {
			return nil, err
		}
		return obj{"currentDeviceId": current, "agents": out, "devices": devices}, nil
	}
	if action == "create" {
		if j.Agent != primaryAgentID {
			return nil, invalid("Only JAgent can create Agents")
		}
		deviceID := str(a, "deviceId")
		if deviceID == "" {
			p, err := getProfile(ctx, s.db, owner, j.Agent)
			if err != nil {
				return nil, err
			}
			deviceID = p.Device
		}
		r, err := getDevice(ctx, s.db, owner, deviceID)
		if err != nil {
			return nil, err
		}
		if r.Hidden {
			return nil, invalid("Restore the device before binding an Agent")
		}
		p := agentProfile{ID: store.Secret("agent_"), Name: str(a, "name"), Device: r.ID, Instructions: str(a, "instructions"), Description: str(a, "description"), Enabled: true, Disabled: stringsFrom(a["disabledTools"])}
		if enabled, ok := a["enabled"].(bool); ok {
			p.Enabled = enabled
		}
		err = store.Transaction(ctx, s.db, func(tx *sql.Tx) error {
			if err := saveAgent(ctx, tx, owner, &p); err != nil {
				return err
			}
			_, err := newConversation(ctx, tx, owner, p.ID, "Chat 1")
			return err
		})
		return p, err
	}
	target, err := getProfile(ctx, s.db, owner, str(a, "agentId"))
	if err != nil {
		return nil, err
	}
	if target.ID == j.Agent {
		return nil, invalid("Cannot delegate to self")
	}
	id := str(a, "sessionId")
	if action == "inspect" {
		c, err := getConversation(ctx, s.db, owner, target.ID, id)
		if err != nil {
			return nil, err
		}
		if c.RequesterAgent == nil || *c.RequesterAgent != j.Agent {
			return nil, invalid("Select your delegated conversation")
		}
		return s.messageExcerpts(ctx, owner, id, "", "")
	}
	if !target.Enabled || strings.TrimSpace(str(a, "text")) == "" {
		return nil, invalid("Enabled target and message are required")
	}
	r := receipt{ID: store.Secret("msg_"), Run: store.Secret("run_"), Agent: target.ID, Session: id, Source: "AGENT", Sender: j.Agent, Text: str(a, "text"), Task: str(a, "taskId"), Model: str(a, "modelId")}
	images, files, err := resolveAttachments(ctx, s.db, owner, j.Request.Session, stringsFrom(a["attachmentIds"]))
	if err != nil {
		return nil, err
	}
	r.Images, r.Files = images, files
	vision, explicit := a["requiresVision"].(bool)
	if !explicit {
		vision = len(images) > 0
	}
	r.Model, err = s.imageModel(ctx, owner, r.Model, vision)
	if err != nil {
		return nil, err
	}
	err = store.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		origin, err := getConversation(ctx, tx, owner, j.Agent, j.Request.Session)
		if err != nil {
			return err
		}
		chain := slices.Clone(origin.DelegationChain)
		if !slices.Contains(chain, j.Agent) {
			chain = append(chain, j.Agent)
		}
		if slices.Contains(chain, target.ID) {
			return invalid("Agent delegation cycle")
		}
		if id == "" {
			sender, err := getProfile(ctx, tx, owner, j.Agent)
			if err != nil {
				return err
			}
			c, err := newConversation(ctx, tx, owner, target.ID, "From "+sender.Name)
			if err != nil {
				return err
			}
			r.Session = c.ID
			if _, err = tx.ExecContext(ctx, "INSERT INTO harness_chat_origins(owner,id,agent,session,task,model,chain) VALUES($1,$2,$3,$4,$5,$6,$7)", owner, r.Session, j.Agent, j.Request.Session, r.Task, j.Request.Model, jsonString(append(chain, target.ID))); err != nil {
				return err
			}
		} else {
			dest, err := getConversation(ctx, tx, owner, target.ID, id)
			if err != nil {
				return err
			}
			task := ""
			if dest.RequesterTask != nil {
				task = *dest.RequesterTask
			}
			if dest.RequesterAgent == nil || *dest.RequesterAgent != j.Agent || dest.RequesterSession == nil || *dest.RequesterSession != j.Request.Session || task != r.Task {
				return invalid("Continue in the originating conversation with the same task")
			}
		}
		if err := linkTask(ctx, tx, owner, j.Agent, r.Task, r.Run, r.Session, true); err != nil {
			return err
		}
		if err := prepareAttachments(ctx, tx, owner, r.Session, r.Images, r.Files); err != nil {
			return err
		}
		r.Parent = j.Request.Run
		if err := enqueue(ctx, tx, owner, r); err != nil {
			return err
		}
		if err := linkWork(ctx, tx, owner, j.Request.Session, j.Request.Run, r.Run); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO harness_delegations(owner,run,agent,conversation,task,read_only) VALUES($1,$2,$3,$4,$5,true)", owner, r.Run, j.Agent, j.Request.Session, r.Task)
		return err
	})
	s.signal("personal-work")
	return r, err
}
