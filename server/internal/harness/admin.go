package harness

import (
	"context"
	"database/sql"
	"os"
	"strings"

	"github.com/differentialmanifold/jagent-harness/server/internal/store"
)

func (s *Server) adminRoutes() {
	s.route("GET /admin/status", adminOnly, func(c *request) (any, error) {
		return obj{"instanceId": s.worker, "pid": os.Getpid(), "version": s.Source.Version, "revision": s.Source.Revision}, nil
	})
	s.route("GET /admin/users", adminOnly, func(c *request) (any, error) {
		rows, err := s.db.QueryContext(c.Context(), `SELECT id,name,COALESCE(username,''),active,password_hash IS NOT NULL,created_at FROM harness_users ORDER BY created_at,id`)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		users := []store.User{}
		for rows.Next() {
			var u store.User
			if err := rows.Scan(&u.ID, &u.Name, &u.Username, &u.Active, &u.HasPassword, &u.Created); err != nil {
				return nil, err
			}
			users = append(users, u)
		}
		return users, rows.Err()
	})
	s.route("POST /admin/users", adminOnly, s.createUser)
	s.route("POST /admin/users/{account}/reset-password", adminOnly, s.manageUser)
	s.route("POST /admin/users/{account}/revoke", adminOnly, s.manageUser)
	s.route("POST /admin/users/{account}/enable", adminOnly, s.manageUser)
	s.route("GET /admin/users/{account}/devices", adminOnly, func(c *request) (any, error) {
		user, err := store.ByAccount(c.Context(), s.db, c.PathValue("account"))
		if err != nil {
			return nil, err
		}
		return s.devices(c.Context(), user.ID, true)
	})
}

func (s *Server) createUser(c *request) (any, error) {
	var b struct{ Username, Name string }
	if err := c.body(&b); err != nil {
		return nil, err
	}
	name, err := username(b.Username, false)
	if err != nil {
		return nil, err
	}
	b.Name = strings.TrimSpace(b.Name)
	if b.Name == "" {
		b.Name = name
	}
	if len(b.Name) > 128 {
		return nil, invalid("Name is too long")
	}
	return insertUser(c.Context(), s.db, name, b.Name, "")
}

func insertUser(ctx context.Context, db reader, name, display, hash string) (store.User, error) {
	u := store.User{ID: store.Secret("user_"), Name: display, Username: name, Active: true, HasPassword: hash != "", Created: now()}
	err := db.QueryRowContext(ctx, `INSERT INTO harness_users(id,username,name,active,created_at,password_hash)
		VALUES($1,$2,$3,true,$4,NULLIF($5,'')) ON CONFLICT DO NOTHING RETURNING id`, u.ID, name, display, u.Created, hash).Scan(&u.ID)
	if err == sql.ErrNoRows {
		return store.User{}, fail(409, "USERNAME_TAKEN", "Username already in use")
	}
	return u, err
}

func (s *Server) manageUser(c *request) (any, error) {
	ctx := c.Context()
	user, err := store.ByAccount(ctx, s.db, c.PathValue("account"))
	if err != nil {
		return nil, err
	}
	err = store.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		if strings.HasSuffix(c.URL.Path, "/enable") {
			_, err := tx.ExecContext(ctx, "UPDATE harness_users SET active=true WHERE id=$1", user.ID)
			return err
		}
		query := "UPDATE harness_users SET active=false WHERE id=$1"
		if strings.HasSuffix(c.URL.Path, "/reset-password") {
			query = "UPDATE harness_users SET password_hash=NULL WHERE id=$1"
		}
		if _, err := tx.ExecContext(ctx, query, user.ID); err != nil {
			return err
		}
		return invalidateLogins(c, tx, user.ID, "")
	})
	return obj{"userId": user.ID, "updated": true}, err
}
