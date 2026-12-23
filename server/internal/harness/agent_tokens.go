package harness

import (
	"database/sql"
	"encoding/json"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/differentialmanifold/jagent-harness/server/internal/store"
)

const agentTokenPrefix = "jat_"

// Match registered routes, never raw URL prefixes. personalRoute enforces agent_primary.
func agentTokenRoute(pattern string) bool {
	const agent = "/api/v1/personal/agents/{agent}"
	const chats = agent + "/conversations"
	const thread = chats + "/{session}"
	switch pattern {
	case "GET /api/v1/access/identity", "GET /api/v1/access/status", "GET /api/v1/models",
		"GET " + chats, "POST " + chats, "POST " + thread,
		"GET " + thread + "/status", "GET " + thread + "/history", "GET " + agent + "/cards":
		return true
	}
	return false
}

type agentToken struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Created      int64  `json:"createdAt"`
	PendingUntil int64  `json:"pendingUntil,omitempty"`
	Token        string `json:"token,omitempty"`
}

func (s *Server) listAgentTokens(c *request) (any, error) {
	// The pairing ID becomes the token ID so an approval can be revoked even during handoff.
	rows, err := s.db.QueryContext(c.Context(), `SELECT id,name,created_at,0 AS pending_until FROM harness_agent_tokens WHERE user_id=$1
        UNION ALL SELECT id,metadata,0,expires_at FROM harness_pairings
        WHERE user_id=$1 AND purpose='AGENT_TOKEN' AND `+livePairing+`
        ORDER BY pending_until DESC,created_at DESC,id`, c.id(), now())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	tokens := []agentToken{}
	for rows.Next() {
		var t agentToken
		if err := rows.Scan(&t.ID, &t.Name, &t.Created, &t.PendingUntil); err != nil {
			return nil, err
		}
		if t.PendingUntil != 0 {
			var preview pairingPreview
			if err := json.Unmarshal([]byte(t.Name), &preview); err != nil {
				return nil, err
			}
			t.Name = preview.Name
		}
		tokens = append(tokens, t)
	}
	return tokens, rows.Err()
}

func agentTokenName(name string) (string, error) {
	name = strings.TrimSpace(name)
	nonPrintable := func(r rune) bool { return !unicode.IsPrint(r) }
	if name == "" || utf8.RuneCountInString(name) > 80 || strings.IndexFunc(name, nonPrintable) >= 0 {
		return "", invalid("Enter an assistant name of 1 to 80 printable characters")
	}
	return name, nil
}

func (s *Server) revokeAgentToken(c *request) (any, error) {
	id := c.PathValue("id")
	err := store.Transaction(c.Context(), s.db, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(c.Context(), "DELETE FROM harness_pairings WHERE user_id=$1 AND id=$2 AND purpose='AGENT_TOKEN'", c.id(), id); err != nil {
			return err
		}
		_, err := tx.ExecContext(c.Context(), "DELETE FROM harness_agent_tokens WHERE user_id=$1 AND id=$2", c.id(), id)
		return err
	})
	return obj{"revoked": true}, err
}
