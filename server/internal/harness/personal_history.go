package harness

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"unicode/utf8"
)

func (s *Server) messageExcerpts(ctx context.Context, owner, id, query, before string) ([]obj, error) {
	sqlText := "SELECT m.id,m.run,m.body,m.created_at,COALESCE(i.images,'[]') FROM harness_messages m LEFT JOIN harness_message_images i ON i.owner=m.owner AND i.session=m.session AND i.id=m.id WHERE m.owner=$1 AND m.session=$2"
	args := []any{owner, id}
	if before != "" {
		sqlText += " AND seq<(SELECT seq FROM harness_messages WHERE owner=$1 AND session=$2 AND id=$3)"
		args = append(args, before)
	}
	rows, err := s.db.QueryContext(ctx, sqlText+" ORDER BY seq DESC", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []obj{}
	for rows.Next() {
		var mid, run, raw, img string
		var ms int64
		if err := rows.Scan(&mid, &run, &raw, &ms, &img); err != nil {
			return nil, err
		}
		var m contextMessage
		if err := json.Unmarshal([]byte(raw), &m); err != nil {
			return nil, err
		}
		text := textOf(m.Content)
		if query != "" && !strings.Contains(strings.ToLower(text), strings.ToLower(query)) {
			continue
		}
		excerpt := []rune(text)
		if len(excerpt) > 1024 {
			excerpt = excerpt[:1024]
		}
		row := obj{"sessionId": id, "messageId": mid, "role": m.Role, "content": string(excerpt), "runId": run, "createdAt": stamp(ms)}
		if len(m.Files) > 0 {
			row["files"] = m.Files
		}
		var images []imageRef
		if err := json.Unmarshal([]byte(img), &images); err != nil {
			return nil, err
		}
		if len(images) > 0 {
			refs := []obj{}
			for i, ref := range imageIDs(mid, images) {
				refs = append(refs, obj{"attachmentId": ref, "name": images[i].Name, "mediaType": images[i].Type})
			}
			row["imageAttachments"] = refs
		}
		out = append(out, row)
		if len(out) == 20 {
			break
		}
	}
	slices.Reverse(out)
	return out, rows.Err()
}

func (s *Server) searchAgentHistory(ctx context.Context, owner, agent string, a obj) ([]obj, error) {
	session, query, scope := str(a, "sessionId"), strings.TrimSpace(str(a, "query")), str(a, "scope")
	if scope == "" {
		scope = "all"
	}
	if !slices.Contains([]string{"all", "personal", "projects"}, scope) {
		return nil, invalid("Unknown history scope")
	}
	if session != "" {
		ss, err := getSession(ctx, s.db, owner, session)
		if err != nil {
			return nil, err
		}
		p, err := getProject(ctx, s.db, owner, ss.Project)
		if err != nil || p.Agent != agent {
			return nil, invalid("Session does not belong to this Agent")
		}
	}
	pivot := str(a, "messageId")
	around := str(a, "action") == "around" || str(a, "action") == "read"
	if !around && (query == "" || len([]rune(query)) > 256) {
		return nil, invalid("A literal search query is required")
	}
	limit := int(asInt(a["limit"]))
	if limit < 1 {
		limit = 10
	}
	limit = min(limit, 20)
	sqlText := `SELECT m.session,m.id,m.body,m.created_at,s.title,p.id FROM harness_messages m JOIN harness_sessions s ON s.owner=m.owner AND s.id=m.session JOIN harness_projects p ON p.owner=s.owner AND p.id=s.project WHERE m.owner=$1 AND p.agent=$2 AND ($3='' OR s.id=$3)`
	args := []any{owner, agent, session}
	if around {
		var seq int64
		if err := s.db.QueryRowContext(ctx, "SELECT seq FROM harness_messages WHERE owner=$1 AND session=$2 AND id=$3", owner, session, pivot).Scan(&seq); err != nil {
			return nil, invalid("Message not found in this conversation")
		}
		sqlText += " AND m.seq BETWEEN $4 AND $5 ORDER BY m.seq"
		args = append(args, seq-3, seq+3)
	} else {
		if scope != "all" && session == "" {
			if scope == "personal" {
				sqlText += " AND EXISTS"
			} else {
				sqlText += " AND NOT EXISTS"
			}
			sqlText += "(SELECT 1 FROM harness_conversations c WHERE c.owner=m.owner AND c.id=m.session)"
		}
		sqlText += " ORDER BY m.created_at DESC,m.seq DESC"
	}
	rows, err := s.db.QueryContext(ctx, sqlText, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []obj{}
	for rows.Next() {
		var id, mid, raw, title, project string
		var stampMS int64
		var m contextMessage
		if err := rows.Scan(&id, &mid, &raw, &stampMS, &title, &project); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(raw), &m); err != nil {
			return nil, err
		}
		text := messageText(m.Message)
		hit := strings.Index(strings.ToLower(text), strings.ToLower(query))
		if !around && hit < 0 {
			continue
		}
		start, maxLen := 0, 1000
		if around {
			maxLen = 4000
		} else if hit > 200 {
			start = hit - 200
			for start < len(text) && !utf8.RuneStart(text[start]) {
				start++
			}
		}
		excerpt := boundedText(text[start:], maxLen)
		row := obj{"sessionId": id, "messageId": mid, "createdAt": stamp(stampMS), "role": m.Role, "title": title, "projectId": project, "content": excerpt, "truncated": start > 0 || len(excerpt) < len(text)}
		if len(m.Files) > 0 {
			row["files"] = m.Files
		}
		out = append(out, row)
		if !around && len(out) >= limit {
			break
		}
	}
	return out, rows.Err()
}
