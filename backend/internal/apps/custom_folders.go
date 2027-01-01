package apps

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"oraos/internal/dirperm"
)

// customBind enthält nur Angaben aus der aufgelösten Konfiguration. Die
// .env-Vorgaben allein sagen nichts über den Benutzer im Container aus.
type customBind struct {
	service, source, target    string
	uid, gid                   string
	readOnly, create, conflict bool
}

func (b customBind) dataFolder(pol Policy) bool {
	if isTimeFile(b.source) || !AllowedHostPath(b.source, pol.Shared) || Overlaps(b.source, pol.Deny) {
		return false
	}
	for _, r := range pol.Shared {
		if b.source == filepath.Clean(r) {
			return false
		}
	}
	return true
}

func customBinds(raw []byte, pol Policy) []customBind {
	if len(pol.Shared) == 0 {
		return nil
	}
	return slices.DeleteFunc(resolvedBinds(raw), func(b customBind) bool { return !b.dataFolder(pol) })
}

// Nur Angaben aus dem jeweiligen Dienst berücksichtigen. Keine Freigabe
// bei widersprüchlichen Kennungen oder einer leeren UID-Variablen.
func bindIdentity(svc map[string]any) (string, string) {
	user := str(svc["user"])
	uid, gid, _ := strings.Cut(user, ":")
	if user != "" && uid == "" {
		return "", ""
	}
	env, _ := svc["environment"].(map[string]any)
	for _, pair := range [][2]string{{"PUID", "PGID"}, {"USERMAP_UID", "USERMAP_GID"}, {"USER_UID", "USER_GID"}} {
		value, ok := env[pair[0]]
		if !ok {
			continue
		}
		u, g := str(value), str(env[pair[1]])
		if u == "" || (uid != "" && uid != u) || (gid != "" && g != "" && gid != g) {
			return "", ""
		}
		uid = u
		if gid == "" {
			gid = g
		}
	}
	return uid, gid
}

// volumes_from vererbt auch die Einbindungen der Quelldienste.
// Konflikte bis zu den ursprünglichen Bind-Mounts zurückverfolgen.
func inheritedConflicts(services map[string]map[string]any) map[string]bool {
	blocked := make(map[string]bool)
	var pending []string
	for _, svc := range services {
		for _, ref := range strList(svc["volumes_from"]) {
			source, mode, _ := strings.Cut(ref, ":")
			uid, _ := bindIdentity(svc)
			owner, _ := bindIdentity(services[source])
			if uid == "" || uid != owner || (mode != "" && mode != "rw") {
				pending = append(pending, source)
			}
		}
	}
	for len(pending) > 0 {
		name := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if blocked[name] {
			continue
		}
		blocked[name] = true
		for _, ref := range strList(services[name]["volumes_from"]) {
			source, _, _ := strings.Cut(ref, ":")
			pending = append(pending, source)
		}
	}
	return blocked
}

// Auch nicht freigabefähige Einbindungen können eine automatische
// Freigabe ausschließen, etwa eine schreibgeschützte RAID-Wurzel.
func resolvedBinds(raw []byte) []customBind {
	var doc struct{ Services map[string]map[string]any }
	if json.Unmarshal(raw, &doc) != nil {
		return nil
	}
	conflicts := inheritedConflicts(doc.Services)
	var result []customBind
	for _, name := range sortedKeys(doc.Services) {
		svc := doc.Services[name]
		uid, gid := bindIdentity(svc)
		volumes, _ := svc["volumes"].([]any)
		for _, entry := range volumes {
			v, _ := entry.(map[string]any)
			if short, ok := entry.(string); ok {
				v = shortBind(short)
			}
			if str(v["type"]) != "bind" {
				continue
			}
			src := filepath.Clean(str(v["source"]))
			bind, _ := v["bind"].(map[string]any)
			create, _ := bind["create_host_path"].(bool)
			val, hasFlag := v["read_only"]
			ro := hasFlag && val != false
			result = append(result, customBind{service: safeName(name), source: src, target: safeName(str(v["target"])), uid: uid, gid: gid, readOnly: ro, create: create, conflict: conflicts[name]})
		}
	}
	return result
}

// Erst nach der Projekt- und Portprüfung anlegen. Die Vorprüfung besitzt
// absichtlich keine Schreibfunktionen. Bestehende Bind-Quellen (auch
// einzelne Dateien) und ausdrücklich schreibgeschützte Mounts auslassen.
func (s *Service) prepareCustomFolders(ctx context.Context, raw []byte, pol Policy) error {
	if s.EnsureFolder == nil {
		return nil
	}
	var shareUID, shareGID string
	if s.ShareIDs != nil {
		shareUID, shareGID = s.ShareIDs()
	}
	for _, b := range customBinds(raw, pol) {
		if b.readOnly || !b.create {
			continue
		}
		if _, err := os.Lstat(b.source); !os.IsNotExist(err) {
			continue
		}
		// Der Pfad ist bereits ein Hostpfad. Keine umgelenkten oder
		// inzwischen ausgetauschten Quellen für die Freigabe vorbereiten.
		p, err := s.EnsureFolder(ctx, b.source, false)
		if err != nil || p != b.source || Overlaps(p, pol.Deny) {
			return composeErr("Dienst „%s“: Ordner für %s bitte in „Dateien“ prüfen.", b.service, b.target)
		}
		// Keine beliebigen IDs aus der Compose-Datei auf dem Host setzen.
		if b.uid == shareUID && b.gid == shareGID {
			p, err = s.createSelectedFolder(ctx, b.source, shareUID, shareGID)
		} else {
			p, err = s.EnsureFolder(ctx, b.source, true)
		}
		if err != nil || p != b.source || Overlaps(p, pol.Deny) {
			return composeErr("Dienst „%s“: Der Ordner für %s konnte nicht angelegt werden. Bitte Pfad und Rechte prüfen.", b.service, b.target)
		}
	}
	return nil
}

// Hinweise zu den gespeicherten Mounts. Modusbits sind nur ein Indiz,
// da ACLs, zusätzliche Gruppen und der Image-Startbefehl mitwirken können.
func (s *Service) customFolderHints(ctx context.Context, id string) []Localized {
	if s.FolderRoots == nil {
		return nil
	}
	raw, err := os.ReadFile(filepath.Join(s.Dir, id, "compose.yaml"))
	if err != nil {
		return nil
	}
	pol := Policy{Shared: s.sharedRoots(ctx), Deny: s.denyDirs(ctx)}
	var hints []Localized
	for _, b := range customBinds(raw, pol) {
		label := b.service + " · " + b.target
		if b.readOnly {
			hints = append(hints, Localized{De: label + " ist schreibgeschützt. Für Schreibzugriff den Schreibschutz der Einbindung ausschalten.", En: label + " is read-only. Disable read-only mode on the mount to allow writes."})
			continue
		}
		fi, err := os.Stat(b.source)
		if err != nil || !fi.IsDir() {
			continue
		}
		st, ok := fi.Sys().(*syscall.Stat_t)
		if !ok {
			continue
		}
		mode := fi.Mode().Perm()
		uid, uerr := strconv.ParseUint(b.uid, 10, 32)
		gid, gerr := strconv.ParseUint(b.gid, 10, 32)
		if uerr != nil || gerr != nil {
			if mode&0003 != 0003 {
				hints = append(hints, Localized{
					De: fmt.Sprintf("%s · Ordner %d:%d (%04o). Prüfe, mit welcher UID und GID die App schreibt. Bei Images mit PUID und PGID beide im Dienst angeben.", label, st.Uid, st.Gid, mode),
					En: fmt.Sprintf("%s · Folder %d:%d (%04o). Check the app’s write UID and GID. For images that support PUID and PGID, set both in the service.", label, st.Uid, st.Gid, mode),
				})
			}
			continue
		}
		bits := mode
		if uint32(uid) == st.Uid {
			bits >>= 6
		} else if acl, err := dirperm.AccessBits(b.source, uint32(uid), uint32(gid)); err == nil {
			bits = acl
		} else if uint32(gid) == st.Gid {
			bits >>= 3
		}
		if uid != 0 && bits&3 != 3 {
			hints = append(hints, Localized{
				De: fmt.Sprintf("%s · Für %d:%d fehlen laut Ordnerrechten möglicherweise Schreib- oder Zugriffsrechte. Ordner %d:%d (%04o). Prüfe die Benutzer- und Gruppen-ID der App.", label, uid, gid, st.Uid, st.Gid, mode),
				En: fmt.Sprintf("%s · Based on the folder mode, %d:%d may lack write or search access. Folder %d:%d (%04o). Check the app’s user and group IDs.", label, uid, gid, st.Uid, st.Gid, mode),
			})
		}
	}
	return hints
}
