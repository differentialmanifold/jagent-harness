package harness

import (
	"context"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/differentialmanifold/jagent-harness/server/internal/store"
)

// Each user keeps a private address book. A one-sided entry reveals nothing
// about the other account. Contact messages never enter the work queue.
const connectedContacts = `SELECT 1 FROM harness_contacts a
 JOIN harness_contacts b ON b.owner=a.peer AND b.peer=a.owner
 JOIN harness_users u ON u.id=a.peer AND u.active WHERE a.owner=$1`
const connectedContact = connectedContacts + ` AND a.peer=$2`

func (s *Server) contactRoutes() {
	s.route("GET /contacts", browserOnly, func(c *request) (any, error) {
		items, err := s.contacts(c.Context(), c.id(), false)
		return obj{"userId": c.id(), "contacts": items}, err
	})
	s.route("PUT /contacts/{peer}", browserOnly, func(c *request) (any, error) {
		var b struct{ Label string }
		if err := c.body(&b); err != nil {
			return nil, err
		}
		peer := c.PathValue("peer")
		b.Label = strings.TrimSpace(b.Label)
		if !identifier.MatchString(peer) || peer == c.id() || b.Label == "" || utf8.RuneCountInString(b.Label) > 64 {
			return nil, invalid("Enter another account ID and a label of up to 64 characters")
		}
		_, err := s.db.ExecContext(c.Context(), `INSERT INTO harness_contacts(owner,peer,label) VALUES($1,$2,$3)
		 ON CONFLICT(owner,peer) DO UPDATE SET label=excluded.label`, c.id(), peer, b.Label)
		return nil, err
	})
	s.route("DELETE /contacts/{peer}", browserOnly, func(c *request) (any, error) {
		_, err := s.db.ExecContext(c.Context(), "DELETE FROM harness_contacts WHERE owner=$1 AND peer=$2", c.id(), c.PathValue("peer"))
		return nil, err
	})
	s.route("GET /contacts/{peer}/messages", browserOnly, func(c *request) (any, error) {
		return s.contactMessages(c.Context(), c.id(), c.PathValue("peer"))
	})
}

func (s *Server) contacts(ctx context.Context, owner string, connectedOnly bool) ([]obj, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT c.peer,c.label,EXISTS(`+connectedContacts+` AND a.peer=c.peer)
	 FROM harness_contacts c WHERE c.owner=$1 ORDER BY c.label,c.peer`, owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []obj{}
	for rows.Next() {
		var peer, label string
		var connected bool
		if err := rows.Scan(&peer, &label, &connected); err != nil {
			return nil, err
		}
		if connected || !connectedOnly {
			out = append(out, obj{"userId": peer, "label": label, "connected": connected})
		}
	}
	return out, rows.Err()
}

func (s *Server) contactMessages(ctx context.Context, owner, peer string) ([]obj, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT sender,body,created FROM harness_contact_messages
	 WHERE EXISTS(`+connectedContact+`) AND ((sender=$1 AND recipient=$2) OR (sender=$2 AND recipient=$1))
	 ORDER BY created DESC,id DESC LIMIT 20`, owner, peer)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []obj{}
	for rows.Next() {
		var sender, text string
		var created int64
		if err := rows.Scan(&sender, &text, &created); err != nil {
			return nil, err
		}
		out = append(out, obj{"senderId": sender, "text": text, "createdAt": created})
	}
	slices.Reverse(out)
	return out, rows.Err()
}

func (s *Server) sendContactMessage(ctx context.Context, owner, peer, text string) (any, error) {
	text = strings.TrimSpace(text)
	if text == "" || utf8.RuneCountInString(text) > 2000 {
		return nil, invalid("Message must contain 1 to 2000 characters")
	}
	id := store.Secret("msg_")
	result, err := s.db.ExecContext(ctx, `INSERT INTO harness_contact_messages(sender,recipient,id,body,created)
	 SELECT $1,$2,$3,$4,$5 WHERE EXISTS(`+connectedContact+`)`, owner, peer, id, text, now())
	if err != nil {
		return nil, err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return nil, err
	}
	if n == 0 {
		return nil, invalid("Both accounts must add each other in Contacts")
	}
	return obj{"messageId": id}, nil
}
