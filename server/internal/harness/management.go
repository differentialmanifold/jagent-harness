package harness

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/differentialmanifold/jagent-harness/server/internal/store"
)

type operation struct {
	Name        string `json:"operation"`
	Description string `json:"description"`
	Schema      obj    `json:"argumentsSchema"`
}

func validateSchema(v any, schema obj) error {
	bad := func() error { return invalid("Argument does not match the operation schema") }
	switch schema["type"] {
	case "object":
		args, ok := v.(map[string]any)
		if !ok {
			return bad()
		}
		props, _ := schema["properties"].(map[string]any)
		for _, k := range stringsFrom(schema["required"]) {
			if _, ok := args[k]; !ok {
				return invalid("Missing argument: " + k)
			}
		}
		for k, val := range args {
			prop, ok := props[k].(map[string]any)
			if !ok {
				if schema["additionalProperties"] == false {
					return invalid("Unknown argument: " + k)
				}
				continue
			}
			if err := validateSchema(val, prop); err != nil {
				return err
			}
		}
	case "string":
		text, ok := v.(string)
		if !ok {
			return bad()
		}
		if options := stringsFrom(schema["enum"]); len(options) > 0 && !slices.Contains(options, text) {
			return bad()
		}
	case "integer", "number":
		if _, ok := v.(float64); !ok {
			return bad()
		}
	case "boolean":
		if _, ok := v.(bool); !ok {
			return bad()
		}
	case "array":
		items, ok := v.([]any)
		if !ok {
			return bad()
		}
		if spec, ok := schema["items"].(map[string]any); ok {
			for _, item := range items {
				if err := validateSchema(item, spec); err != nil {
					return err
				}
			}
		}
	}
	return nil
}
func (s *Server) manage(ctx context.Context, owner string, j job, action obj) (any, error) {
	if j.Agent != mainbot {
		return nil, invalid("Management requires mainbot")
	}
	var operations map[string][]operation
	b, err := bundled.ReadFile("builtin/operations.json")
	if err != nil {
		return nil, err
	}
	if err = json.Unmarshal(b, &operations); err != nil {
		return nil, err
	}
	if str(action, "action") == "describe" {
		resource := str(action, "resource")
		if j.RepairTarget != "" {
			matches := []operation{}
			for _, kind := range []string{"agents", "projects"} {
				for _, op := range operations[kind] {
					if (resource == "" || resource == kind) && (op.Name == "projects.repairSession" || op.Name == "agents.repairConversation") {
						matches = append(matches, op)
					}
				}
			}
			return matches, nil
		}
		if resource == "" {
			return obj{"resources": slices.Sorted(maps.Keys(operations))}, nil
		}
		ops, ok := operations[resource]
		if !ok {
			return nil, invalid("Unknown resource")
		}
		return ops, nil
	}
	name := str(action, "operation")
	if j.RepairTarget != "" && name != "agents.repairConversation" && name != "projects.repairSession" {
		return nil, invalid("Only session repair is available in recovery")
	}
	resource, _, _ := strings.Cut(name, ".")
	ops := operations[resource]
	i := slices.IndexFunc(ops, func(op operation) bool { return op.Name == name })
	if i < 0 {
		return nil, invalid("Unknown operation")
	}
	args, _ := action["arguments"].(map[string]any)
	if err := validateSchema(args, ops[i].Schema); err != nil {
		return nil, err
	}
	if resource == "models" {
		return s.manageModels(ctx, owner, name, args)
	}
	if resource == "knowledge" {
		scope := str(args, "scope")
		if scope == "project" {
			ss, err := getSession(ctx, s.db, owner, str(args, "sessionId"))
			if err != nil {
				return nil, err
			}
			scope = "project/" + ss.Project
		} else if scope != "global" && scope != "agent-global" {
			return nil, invalid("Unknown scope")
		}
		files, err := s.files(ctx, owner, scope, false)
		if err != nil {
			return nil, err
		}
		if name == "knowledge.list" {
			out := []obj{}
			for _, p := range slices.Sorted(maps.Keys(files)) {
				out = append(out, files[p].view(false))
			}
			return out, nil
		}
		p, err := normalized(str(args, "path"))
		if err != nil || !editable(p) {
			return nil, invalid("Invalid knowledge file path")
		}
		switch name {
		case "knowledge.read":
			if f, ok := files[p]; ok {
				return f.view(true), nil
			}
			return nil, sql.ErrNoRows
		case "knowledge.write":
			err = store.Transaction(ctx, s.db, func(tx *sql.Tx) error {
				return writeFile(ctx, tx, owner, scope, p, str(args, "content"), str(args, "contentType"))
			})
			return obj{"path": p}, err
		case "knowledge.remove":
			_, err = s.db.ExecContext(ctx, "DELETE FROM harness_knowledge WHERE owner=$1 AND scope=$2 AND path=$3", owner, scope, p)
			return obj{"removed": p}, err
		}
	}
	agent := str(args, "agentId")
	id := str(args, "sessionId")
	switch name {
	case "agents.changes":
		return s.changes(ctx, owner, agent, asInt(args["beforeRevision"]))
	case "agents.undoKnowledge":
		return s.undoChange(ctx, owner, agent, str(args, "changeId"), args)
	case "agents.deleteConversation":
		return nil, s.deleteSession(ctx, owner, id, agent)
	case "projects.deleteSession":
		return nil, s.deleteSession(ctx, owner, id, "")
	case "runners.browse":
		return s.browsePath(ctx, owner, str(args, "runnerId"), str(args, "path"))
	case "runners.setVisibility":
		hidden, _ := args["hidden"].(bool)
		return s.visibility(ctx, owner, str(args, "runnerId"), hidden)
	case "agents.list":
		agents, err := s.agents(ctx, owner, true)
		return obj{"agents": agents, "mainbotAgentId": mainbot}, err
	case "agents.create":
		a := maps.Clone(args)
		a["action"] = "create"
		return s.agentAction(ctx, owner, j, a)
	case "agents.read":
		return getAgent(ctx, s.db, owner, agent)
	case "agents.tasks":
		return s.cards(ctx, owner, agent)
	case "agents.update":
		p, err := getProfile(ctx, s.db, owner, agent)
		if err != nil {
			return nil, err
		}
		if asInt(args["revision"]) != int64(p.Revision) {
			return nil, fail(409, "REVISION_CONFLICT", "Reload profile")
		}
		if err = json.Unmarshal([]byte(jsonString(args["changes"])), &p); err != nil {
			return nil, invalid("Invalid profile changes")
		}
		var memory *string
		if changes, _ := args["changes"].(obj); changes["memory"] != nil {
			memory = &p.Memory
		}
		err = s.updateAgent(ctx, owner, &p, memory)
		return p, err
	case "agents.tools":
		p, err := getProfile(ctx, s.db, owner, agent)
		if err != nil {
			return nil, err
		}
		return personalCatalog(p), nil
	case "agents.skills", "agents.readSkill":
		files, err := s.agentFiles(ctx, owner, agent)
		if err != nil {
			return nil, err
		}
		if name == "agents.skills" {
			return manifests(files), nil
		}
		if f, ok := files[str(args, "path")]; ok {
			return f.view(true), nil
		}
		return nil, sql.ErrNoRows
	case "agents.editKnowledge":
		a, _ := args["change"].(map[string]any)
		return s.editKnowledge(ctx, owner, agent, "", str(a, "action"), "AGENT", a)
	case "agents.conversations":
		rows, err := s.db.QueryContext(ctx, conversationsSQL+" ORDER BY c.created", owner, agent)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		out := []conversation{}
		for rows.Next() {
			v, err := scanConversation(rows)
			if err != nil {
				return nil, err
			}
			out = append(out, v)
		}
		return out, rows.Err()
	case "agents.history":
		if _, err := getConversation(ctx, s.db, owner, agent, id); err != nil {
			return nil, err
		}
		return s.messageExcerpts(ctx, owner, id, "", "")
	case "agents.createConversation":
		if _, err := getProfile(ctx, s.db, owner, agent); err != nil {
			return nil, err
		}
		var v conversation
		err := store.Transaction(ctx, s.db, func(tx *sql.Tx) error {
			var err error
			v, err = newConversation(ctx, tx, owner, agent, str(args, "title"))
			return err
		})
		return v, err
	case "agents.renameConversation", "projects.renameSession":
		if name == "agents.renameConversation" {
			if _, err := getConversation(ctx, s.db, owner, agent, id); err != nil {
				return nil, err
			}
		}
		title := strings.TrimSpace(str(args, "title"))
		if title == "" {
			return nil, invalid("title is required")
		}
		_, err := s.db.ExecContext(ctx, "UPDATE harness_sessions SET title=$1 WHERE owner=$2 AND id=$3", title, owner, id)
		if err != nil {
			return nil, err
		}
		return getSession(ctx, s.db, owner, id)
	case "agents.repairConversation", "projects.repairSession":
		return s.repairHistory(ctx, owner, j, name, args)
	case "projects.outputLimit":
		return s.projectOutputSettings(ctx, owner, id, args)
	case "projects.list":
		return s.ownedProjects(ctx, owner, str(args, "ownerAgentId"))
	case "projects.inspect":
		ss, err := getSession(ctx, s.db, owner, id)
		if err != nil {
			return nil, err
		}
		rows, err := s.messageExcerpts(ctx, owner, id, str(args, "query"), str(args, "before"))
		return obj{"session": ss, "messages": rows}, err
	case "projects.createSession":
		var b sessionOptions
		if err := json.Unmarshal([]byte(jsonString(args)), &b); err != nil {
			return nil, err
		}
		return s.newProjectSession(ctx, owner, str(args, "ownerAgentId"), b)
	case "projects.tools", "projects.selectTools":
		ss, err := getSession(ctx, s.db, owner, id)
		if err != nil {
			return nil, err
		}
		p, err := getProject(ctx, s.db, owner, ss.Project)
		if err != nil {
			return nil, err
		}
		r, err := getRunner(ctx, s.db, owner, p.Runner)
		if err != nil {
			return nil, err
		}
		if name == "projects.selectTools" {
			p.Enabled, err = selection(r.Tools, stringsFrom(args["enabledTools"]))
			if err != nil {
				return nil, err
			}
			_, err = s.db.ExecContext(ctx, "UPDATE harness_projects SET tools=$1 WHERE owner=$2 AND id=$3", jsonString(p.Enabled), owner, p.ID)
		}
		return obj{"projectId": p.ID, "runnerId": p.Runner, "enabledTools": p.Enabled, "availableTools": r.Tools}, err
	case "runners.inspect":
		return getRunner(ctx, s.db, owner, str(args, "runnerId"))
	case "runners.list":
		hidden, _ := args["includeHidden"].(bool)
		rows, err := s.db.QueryContext(ctx, "SELECT descriptor,last_seen,hidden FROM harness_runners WHERE owner=$1 AND (NOT hidden OR $2) ORDER BY id", owner, hidden)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		out := []runnerSummary{}
		for rows.Next() {
			r, err := scanRunner(rows)
			if err != nil {
				return nil, err
			}
			out = append(out, r.runnerSummary)
		}
		return out, rows.Err()
	}
	return nil, fmt.Errorf("unsupported management operation %s", name)
}
func (s *Server) manageModels(ctx context.Context, owner, name string, a obj) (any, error) {
	cat, err := s.catalog(ctx, owner)
	if err != nil {
		return nil, err
	}
	if name == "models.list" {
		return s.safeCatalog(cat), nil
	}
	id := str(a, "id")
	if name == "models.test" {
		return s.testModel(ctx, owner, id)
	}
	if int64(cat.Revision) != asInt(a["revision"]) {
		return nil, invalid("Model catalog changed")
	}
	i := slices.IndexFunc(cat.Models, func(p profile) bool { return p.ID == id })
	if name != "models.add" && i < 0 {
		return nil, invalid("Unknown model ID")
	}
	switch name {
	case "models.add":
		p := profile{Enabled: true, Provider: "openai-compatible", Window: 128000, Inputs: []string{"text"}, Capabilities: []string{}, Timeout: 120, Stream: true, Usage: true}
		if err = json.Unmarshal([]byte(jsonString(a["model"])), &p); err != nil {
			return nil, invalid("Invalid model")
		}
		if ref := str(a, "credentialsFrom"); ref != "" {
			src := slices.IndexFunc(cat.Models, func(m profile) bool { return m.ID == ref && m.BaseURL == p.BaseURL && m.Provider == p.Provider })
			if src < 0 {
				return nil, invalid("A credential may only be reused with its original endpoint")
			}
			p.APIKey = cat.Models[src].APIKey
		}
		cat.Models = append(cat.Models, p)
	case "models.update":
		previous := cat.Models[i].BaseURL
		changes, _ := a["changes"].(map[string]any)
		if err = json.Unmarshal([]byte(jsonString(changes)), &cat.Models[i]); err != nil {
			return nil, invalid("Invalid model changes")
		}
		if previous != cat.Models[i].BaseURL {
			cat.Models[i].APIKey = ""
		}
	case "models.remove":
		if id == cat.Default {
			return nil, invalid("Choose another default first")
		}
		cat.Models = slices.Delete(cat.Models, i, i+1)
	case "models.default":
		cat.Default = id
	default:
		return nil, errors.New("unknown model operation")
	}
	return s.saveCatalog(ctx, owner, cat)
}
