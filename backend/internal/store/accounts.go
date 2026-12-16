package store

import (
	"context"
	"database/sql"
	"errors"
	"slices"
)

// ErrLastAdmin verhindert, dass das letzte aktive Admin-Konto verschwindet.
var ErrLastAdmin = errors.New("store: letztes Admin-Konto")

// ListUsers liefert alle Konten, sortiert nach Name.
func (s *Store) ListUsers(ctx context.Context) ([]User, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT "+userCols+" FROM users ORDER BY name COLLATE NOCASE")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []User{}
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

func activeAdminsExcept(ctx context.Context, tx *sql.Tx, userID int64) (int, error) {
	var n int
	err := tx.QueryRowContext(ctx,
		"SELECT COUNT(*) FROM users WHERE role = 'admin' AND disabled = 0 AND id <> ?", userID).Scan(&n)
	return n, err
}

// UpdateUser ändert Rolle und/oder Sperre. Das letzte aktive Admin-Konto
// darf weder herabgestuft noch gesperrt werden. Beim Sperren enden alle
// Sitzungen des Kontos.
func (s *Store) UpdateUser(ctx context.Context, userID int64, role *string, disabled *bool) (User, error) {
	var u User
	err := s.tx(ctx, func(tx *sql.Tx) error {
		cur, err := scanUser(tx.QueryRowContext(ctx, "SELECT "+userCols+" FROM users WHERE id = ?", userID))
		if err != nil {
			return err
		}
		newRole, newDisabled := cur.Role, cur.Disabled
		if role != nil {
			if *role != RoleAdmin && *role != RoleUser {
				return errors.New("store: unbekannte Rolle")
			}
			newRole = *role
		}
		if disabled != nil {
			newDisabled = *disabled
		}
		if cur.IsAdmin() && (newRole != RoleAdmin || newDisabled) {
			n, err := activeAdminsExcept(ctx, tx, userID)
			if err != nil {
				return err
			}
			if n == 0 {
				return ErrLastAdmin
			}
		}
		if _, err := tx.ExecContext(ctx, "UPDATE users SET role = ?, disabled = ?, updated_at = unixepoch() WHERE id = ?",
			newRole, newDisabled, userID); err != nil {
			return err
		}
		if newDisabled || newRole != cur.Role {
			if _, err := tx.ExecContext(ctx, "DELETE FROM sessions WHERE user_id = ?", userID); err != nil {
				return err
			}
		}
		u, err = scanUser(tx.QueryRowContext(ctx, "SELECT "+userCols+" FROM users WHERE id = ?", userID))
		return err
	})
	return u, err
}

// DeleteUser löscht ein Konto samt Sitzungen, Gruppen- und Freigabe-Rechten.
func (s *Store) DeleteUser(ctx context.Context, userID int64) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		cur, err := scanUser(tx.QueryRowContext(ctx, "SELECT "+userCols+" FROM users WHERE id = ?", userID))
		if err != nil {
			return err
		}
		if cur.IsAdmin() {
			n, err := activeAdminsExcept(ctx, tx, userID)
			if err != nil {
				return err
			}
			if n == 0 {
				return ErrLastAdmin
			}
		}
		for _, q := range []string{
			"DELETE FROM sessions WHERE user_id = ?",
			"DELETE FROM share_access WHERE kind = 'user' AND principal_id = ?",
			"DELETE FROM users WHERE id = ?",
		} {
			if _, err := tx.ExecContext(ctx, q, userID); err != nil {
				return err
			}
		}
		return nil
	})
}

// Group ist eine Benutzergruppe.
type Group struct {
	ID      int64   `json:"id"`
	Name    string  `json:"name"`
	Members []int64 `json:"members"`
}

// ListGroups liefert alle Gruppen mit Mitgliedern.
func (s *Store) ListGroups(ctx context.Context) ([]Group, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT id, name FROM groups ORDER BY name COLLATE NOCASE")
	if err != nil {
		return nil, err
	}
	out := []Group{}
	idx := map[int64]int{}
	for rows.Next() {
		var g Group
		if err := rows.Scan(&g.ID, &g.Name); err != nil {
			rows.Close()
			return nil, err
		}
		g.Members = []int64{}
		idx[g.ID] = len(out)
		out = append(out, g)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	m, err := s.db.QueryContext(ctx, "SELECT group_id, user_id FROM group_members ORDER BY user_id")
	if err != nil {
		return nil, err
	}
	defer m.Close()
	for m.Next() {
		var gid, uid int64
		if err := m.Scan(&gid, &uid); err != nil {
			return nil, err
		}
		if i, ok := idx[gid]; ok {
			out[i].Members = append(out[i].Members, uid)
		}
	}
	return out, m.Err()
}

// GroupByID sucht eine Gruppe.
func (s *Store) GroupByID(ctx context.Context, id int64) (Group, error) {
	gs, err := s.ListGroups(ctx)
	if err != nil {
		return Group{}, err
	}
	for _, g := range gs {
		if g.ID == id {
			return g, nil
		}
	}
	return Group{}, ErrNotFound
}

// UserGroups liefert die Gruppen-IDs eines Kontos (für alle Konten auf einmal).
func (s *Store) UserGroups(ctx context.Context) (map[int64][]int64, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT user_id, group_id FROM group_members ORDER BY group_id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64][]int64{}
	for rows.Next() {
		var uid, gid int64
		if err := rows.Scan(&uid, &gid); err != nil {
			return nil, err
		}
		out[uid] = append(out[uid], gid)
	}
	return out, rows.Err()
}

func setMembers(ctx context.Context, tx *sql.Tx, groupID int64, members []int64) error {
	if _, err := tx.ExecContext(ctx, "DELETE FROM group_members WHERE group_id = ?", groupID); err != nil {
		return err
	}
	for _, uid := range uniq(members) {
		if _, err := tx.ExecContext(ctx, "INSERT INTO group_members(group_id, user_id) VALUES (?, ?)", groupID, uid); err != nil {
			if isForeignKey(err) {
				return ErrNotFound
			}
			return err
		}
	}
	return nil
}

// CreateGroup legt eine Gruppe an.
func (s *Store) CreateGroup(ctx context.Context, name string, members []int64) (Group, error) {
	var id int64
	err := s.tx(ctx, func(tx *sql.Tx) error {
		err := tx.QueryRowContext(ctx, "INSERT INTO groups(name, created_at) VALUES (?, unixepoch()) RETURNING id", name).Scan(&id)
		if isUnique(err) {
			return ErrExists
		}
		if err != nil {
			return err
		}
		return setMembers(ctx, tx, id, members)
	})
	if err != nil {
		return Group{}, err
	}
	return s.GroupByID(ctx, id)
}

// UpdateGroup benennt eine Gruppe um und setzt ihre Mitglieder.
func (s *Store) UpdateGroup(ctx context.Context, id int64, name string, members []int64) (Group, error) {
	err := s.tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, "UPDATE groups SET name = ? WHERE id = ?", name, id)
		if isUnique(err) {
			return ErrExists
		}
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return ErrNotFound
		}
		return setMembers(ctx, tx, id, members)
	})
	if err != nil {
		return Group{}, err
	}
	return s.GroupByID(ctx, id)
}

// DeleteGroup löscht eine Gruppe samt Freigabe-Rechten.
func (s *Store) DeleteGroup(ctx context.Context, id int64) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "DELETE FROM share_access WHERE kind = 'group' AND principal_id = ?", id); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, "DELETE FROM groups WHERE id = ?", id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return ErrNotFound
		}
		return nil
	})
}

// SetUserGroups setzt die Gruppen eines Kontos.
func (s *Store) SetUserGroups(ctx context.Context, userID int64, groups []int64) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "DELETE FROM group_members WHERE user_id = ?", userID); err != nil {
			return err
		}
		for _, gid := range uniq(groups) {
			if _, err := tx.ExecContext(ctx, "INSERT INTO group_members(group_id, user_id) VALUES (?, ?)", gid, userID); err != nil {
				if isForeignKey(err) {
					return ErrNotFound
				}
				return err
			}
		}
		return nil
	})
}

func uniq(v []int64) []int64 {
	out := slices.Clone(v)
	slices.Sort(out)
	return slices.Compact(out)
}
