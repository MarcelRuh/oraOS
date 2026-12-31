package store

import (
	"context"
	"errors"
	"testing"
)

func TestAccountsAndGroups(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	anna := mkUser(t, s, "anna", RoleAdmin)
	ben := mkUser(t, s, "ben", RoleUser)

	// Letztes Admin-Konto bleibt.
	user, yes := RoleUser, true
	if _, err := s.UpdateUser(ctx, anna.ID, &user, nil); !errors.Is(err, ErrLastAdmin) {
		t.Fatalf("Herabstufen des letzten Admins: %v", err)
	}
	if _, err := s.UpdateUser(ctx, anna.ID, nil, &yes); !errors.Is(err, ErrLastAdmin) {
		t.Fatalf("Sperren des letzten Admins: %v", err)
	}
	if err := s.DeleteUser(ctx, anna.ID); !errors.Is(err, ErrLastAdmin) {
		t.Fatalf("Löschen des letzten Admins: %v", err)
	}
	u, err := s.UpdateUser(ctx, ben.ID, nil, &yes)
	if err != nil || !u.Disabled {
		t.Fatalf("Sperren: %+v %v", u, err)
	}

	g, err := s.CreateGroup(ctx, "familie", []int64{anna.ID, ben.ID, ben.ID})
	if err != nil || len(g.Members) != 2 {
		t.Fatalf("Gruppe: %+v %v", g, err)
	}
	if _, err := s.CreateGroup(ctx, "FAMILIE", nil); !errors.Is(err, ErrExists) {
		t.Fatalf("doppelte Gruppe: %v", err)
	}
	if _, err := s.CreateGroup(ctx, "x", []int64{999}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unbekanntes Mitglied: %v", err)
	}
	g, err = s.UpdateGroup(ctx, g.ID, "eltern", []int64{anna.ID})
	if err != nil || g.Name != "eltern" || len(g.Members) != 1 {
		t.Fatalf("Gruppe ändern: %+v %v", g, err)
	}
	if err := s.SetUserGroups(ctx, ben.ID, []int64{g.ID}); err != nil {
		t.Fatal(err)
	}
	ug, _ := s.UserGroups(ctx)
	if len(ug[ben.ID]) != 1 {
		t.Fatalf("Gruppen von ben: %v", ug)
	}

	sh, err := s.SaveShare(ctx, Share{Name: "Fotos", Dataset: "tank/fotos", Access: []ShareAccess{
		{Kind: "user", ID: ben.ID, Level: "read"}, {Kind: "group", ID: g.ID, Level: "write"}, {Kind: "everyone", ID: 7, Level: "read"}}})
	if err != nil || len(sh.Access) != 3 {
		t.Fatalf("Freigabe: %+v %v", sh, err)
	}
	if _, err := s.SaveShare(ctx, Share{Name: "fotos", Dataset: "tank/x"}); !errors.Is(err, ErrExists) {
		t.Fatalf("doppelte Freigabe: %v", err)
	}
	if err := s.DeleteUser(ctx, ben.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteGroup(ctx, g.ID); err != nil {
		t.Fatal(err)
	}
	sh, _ = s.ShareByID(ctx, sh.ID)
	if len(sh.Access) != 1 || sh.Access[0].Kind != "everyone" || sh.Access[0].ID != 0 {
		t.Fatalf("Rechte nach Löschen: %+v", sh.Access)
	}
	sh.Comment = "Urlaub"
	sh.ID = 0
	if _, err := s.SaveShare(ctx, Share{ID: 999, Name: "y", Dataset: "tank/y"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unbekannte Freigabe: %v", err)
	}
	all, _ := s.ListShares(ctx)
	if err := s.DeleteShare(ctx, all[0].ID); err != nil {
		t.Fatal(err)
	}
}

func TestPoliciesChannelsApps(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	for _, ds := range []string{"tank/fotos", "tank/fotos/2025", "tank/fotosalt"} {
		if err := s.SetPolicy(ctx, SnapshotPolicy{Dataset: ds, Enabled: true, Daily: 7}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.DeletePoliciesUnder(ctx, "tank/fotos"); err != nil {
		t.Fatal(err)
	}
	ps, _ := s.ListPolicies(ctx)
	if len(ps) != 1 || ps[0].Dataset != "tank/fotosalt" {
		t.Fatalf("Regeln: %+v", ps)
	}

	c, err := s.SaveChannel(ctx, Channel{Kind: "ntfy", Name: "Handy", MinLevel: "warning", Enabled: true,
		Config: map[string]string{"topic": "nas"}, Secret: "x"})
	if err != nil || c.ID == 0 || c.Config["topic"] != "nas" {
		t.Fatalf("Kanal: %+v %v", c, err)
	}
	_ = s.SetChannelError(ctx, c.ID, "kaputt")
	c.Name = "Telefon"
	c, err = s.SaveChannel(ctx, c)
	if err != nil || c.Name != "Telefon" || c.LastError != "" {
		t.Fatalf("Kanal ändern: %+v %v", c, err)
	}
	if _, err := s.SaveChannel(ctx, Channel{ID: 99, Kind: "ntfy", Name: "x", MinLevel: "info"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unbekannter Kanal: %v", err)
	}
	for i := 0; i < 3; i++ {
		if _, err := s.AddNotification(ctx, Notification{Level: "info", Title: "t", Message: "m"}); err != nil {
			t.Fatal(err)
		}
	}
	ns, _ := s.ListNotifications(ctx, 2)
	if len(ns) != 2 || ns[0].ID < ns[1].ID {
		t.Fatalf("Meldungen: %+v", ns)
	}

	a, err := s.CreateApp(ctx, App{ID: "jellyfin", Name: "Jellyfin", Pool: "tank", Dataset: "tank/apps/jellyfin",
		Ports: map[string]int{"web": 8096}, Settings: map[string]string{"a": "b"}, State: "installing"})
	if err != nil || a.Ports["web"] != 8096 || a.Settings["a"] != "b" {
		t.Fatalf("App: %+v %v", a, err)
	}
	if _, err := s.CreateApp(ctx, a); !errors.Is(err, ErrExists) {
		t.Fatalf("doppelte App: %v", err)
	}
	if err := s.SetAppState(ctx, "jellyfin", "running", ""); err != nil {
		t.Fatal(err)
	}
	if err := s.SetAppState(ctx, "nope", "running", ""); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	_ = s.DeleteApp(ctx, "jellyfin")
	if _, err := s.AppByID(ctx, "jellyfin"); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
}

func TestShareFolderMigration(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	s, err := Open(ctx, dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	// Ausgangslage vor der Ordnerauswahl mit vorhandener Freigabe und Rechten.
	for _, name := range []string{"folder_path", "folder_source", "folder_inode"} {
		exec(t, s, "ALTER TABLE shares DROP COLUMN "+name)
	}
	exec(t, s, "DELETE FROM schema_migrations WHERE version=4")
	exec(t, s, "INSERT INTO shares(id,name,dataset,created_at,updated_at) VALUES (10,'Bilder','tank/bilder',0,0)")
	exec(t, s, "INSERT INTO share_access(share_id,kind,principal_id,level) VALUES (10,'everyone',0,'read')")
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(ctx, dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	sh, err := s.ShareByID(ctx, 10)
	if err != nil || sh.Name != "Bilder" || sh.Dataset != "tank/bilder" || sh.FolderPath != "" || sh.FolderSource != "" || sh.FolderInode != 0 || len(sh.Access) != 1 || sh.Access[0].Kind != "everyone" || sh.Access[0].Level != "read" {
		t.Fatalf("Freigabe nach Update: %+v %v", sh, err)
	}
}
