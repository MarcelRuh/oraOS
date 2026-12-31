package apps

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
	"gopkg.in/yaml.v3"
	"oraos/internal/plans"
	"oraos/internal/safeopen"
	"oraos/internal/store"
	"oraos/internal/svc"
	"oraos/internal/sysexec"
)

type ComposeImportMount struct {
	Service   string `json:"service"`
	Source    string `json:"source"`
	Target    string `json:"target"`
	directory bool   // Benannte Volumes müssen Verzeichnisse sein.
}
type ComposeImportPreview struct {
	Layout      string               `json:"layout"`
	ComposeFile string               `json:"composeFile"`
	HasEnv      bool                 `json:"hasEnv"`
	Services    []string             `json:"services"`
	Mounts      []ComposeImportMount `json:"mounts"`
	Revision    string               `json:"revision"`
}
type composePackage struct {
	ComposeImportPreview
	root  *os.Root
	dir   *os.File
	usb   bool
	input CustomInput
	app   store.App
	env   map[string]string
}

func (s *Service) PreviewComposeImport(ctx context.Context, a plans.Actor, folder, name string) (ComposeImportPreview, error) {
	p, err := s.composePackage(ctx, a, folder, name)
	if err != nil {
		return ComposeImportPreview{}, err
	}
	defer p.close()
	return p.ComposeImportPreview, nil
}

func (s *Service) ImportCompose(ctx context.Context, a plans.Actor, folder, name, revision string) (store.Job, error) {
	p, err := s.composePackage(ctx, a, folder, name)
	if err != nil {
		return store.Job{}, err
	}
	if revision != p.Revision {
		p.close()
		return store.Job{}, svc.Conflict("import_changed", "Die Importdaten haben sich geändert. Bitte erneut prüfen.")
	}
	if err = s.acquire(name, "restore"); err != nil {
		p.close()
		return store.Job{}, err
	}
	s.audit(ctx, a, JobRestore, "started", map[string]any{"id": name, "import": true})
	job, err := s.startJob(ctx, a, JobRestore, name, func(ctx context.Context, progress progressFn) (any, error) {
		defer p.close()
		progress(.03, "App-Daten werden vorbereitet …")
		if err := s.checkMoveTarget(ctx, p.app); err != nil {
			return nil, err
		}
		dir, err := s.dataDir(ctx, a, p.app)
		if err != nil {
			return nil, err
		}
		stage, err := os.MkdirTemp(dir, ".oraos-import-")
		if err != nil {
			return nil, err
		}
		defer os.RemoveAll(stage)
		progress(.06, "Datenmenge und freien Speicher prüfen …")
		var st unix.Statfs_t
		if err := unix.Statfs(stage, &st); err != nil {
			return nil, err
		}
		size, err := p.measure(ctx, st.Bavail*uint64(st.Bsize))
		if err != nil {
			return nil, err
		}
		progress(.1, "App-Daten und Volumes werden kopiert …")
		if err := p.copyData(ctx, stage, &importCounter{total: size, progress: progress}); err != nil {
			return nil, err
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		app, err := s.Store.CreateApp(ctx, p.app)
		if err != nil {
			return nil, err
		}
		if err := unix.Renameat2(unix.AT_FDCWD, stage, unix.AT_FDCWD, filepath.Join(dir, "import"), unix.RENAME_NOREPLACE); err != nil {
			_ = s.Store.DeleteApp(context.Background(), name)
			return nil, err
		}
		s.publish(name)
		err = s.runCustom(ctx, a, app, []byte(p.input.Compose), p.input.Env, p.env, func(n float64, msg string) { progress(.55+.45*n, msg) })
		return map[string]string{"appId": name}, err
	}, "Der Import ist fehlgeschlagen. Bitte Datenordner, Speicherplatz und App-Status prüfen.")
	if err != nil {
		p.close()
	}
	return job, err
}

func invalidPackage(msg string) error { return svc.Bad("invalid_import", msg) }

func (s *Service) openImportDir(ctx context.Context, folder string) (*os.File, uint64, error) {
	if strings.HasPrefix(folder, sysexec.ExternalRoot) {
		if err := s.ready(); err != nil {
			return nil, 0, err
		}
		if s.OpenUSBImport == nil {
			return nil, 0, svc.Conflict("import_offline", "Das USB-Laufwerk ist nicht verfügbar.")
		}
		return s.OpenUSBImport(ctx, folder)
	}
	dir, err := s.BackupFolder(ctx, folder, false)
	if err != nil {
		return nil, 0, err
	}
	fd, err := safeopen.Open(unix.AT_FDCWD, dir, &unix.OpenHow{Flags: unix.O_DIRECTORY | unix.O_RDONLY | unix.O_CLOEXEC, Resolve: unix.RESOLVE_NO_SYMLINKS})
	if err != nil {
		return nil, 0, invalidPackage("Der Importordner ist nicht verfügbar oder enthält einen Verweis.")
	}
	return os.NewFile(uintptr(fd), dir), 0, nil
}

func (p *composePackage) close() {
	p.root.Close()
	p.dir.Close()
}

func (s *Service) composePackage(ctx context.Context, a plans.Actor, folder, name string) (*composePackage, error) {
	if !a.Admin {
		return nil, svc.Forbidden("forbidden", "Das darf nur ein Administrator.")
	}
	if !strings.HasPrefix(folder, "/") || !customNameRe.MatchString(name) {
		return nil, invalidPackage("Bitte einen Ordner und einen gültigen App-Namen wählen.")
	}
	dir, mount, err := s.openImportDir(ctx, folder)
	if err != nil {
		return nil, err
	}
	fd := int(dir.Fd())
	root, err := os.OpenRoot(fmt.Sprintf("/proc/self/fd/%d", fd))
	if err != nil {
		dir.Close()
		return nil, err
	}
	p := &composePackage{root: root, dir: dir, usb: mount != 0, ComposeImportPreview: ComposeImportPreview{Mounts: []ComposeImportMount{}}}
	if err = p.read(name, path.Base(folder)); err == nil {
		p.app, p.env, err = s.customPlan(ctx, a, p.input)
	}
	if err == nil {
		p.input.Pool = p.app.Pool
		_, err = s.PreflightCustom(ctx, a, p.input)
	}
	if err == nil {
		err = s.checkMoveTarget(ctx, p.app)
	}
	if err == nil {
		if _, e := os.Lstat(filepath.Join(s.Dir, name)); !errors.Is(e, fs.ErrNotExist) {
			err = errMoveOccupied
		}
	}
	if err == nil {
		var info unix.Stat_t
		err = unix.Fstat(fd, &info)
		input, _ := json.Marshal([]any{info.Dev, info.Ino, mount, folder, p.input, p.ComposeImportPreview})
		p.Revision = fmt.Sprintf("%x", sha256.Sum256(input))
	}
	if err != nil {
		p.close()
		return nil, err
	}
	return p, nil
}

func (p *composePackage) read(name, folderName string) error {
	for _, file := range []string{"compose.yaml", "compose.yml", "docker-compose.yaml", "docker-compose.yml"} {
		if _, err := p.root.Lstat(file); errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if p.ComposeFile != "" {
			return invalidPackage("Bitte nur eine Compose-Datei in den Importordner legen.")
		}
		p.ComposeFile = file
	}
	if p.ComposeFile == "" {
		return invalidPackage("Im Ordner fehlt compose.yaml oder docker-compose.yml.")
	}
	for _, file := range []string{"compose.override.yaml", "compose.override.yml", "docker-compose.override.yaml", "docker-compose.override.yml"} {
		if _, err := p.root.Lstat(file); !errors.Is(err, fs.ErrNotExist) {
			return invalidPackage("Die zusätzliche Datei „" + file + "“ kann Einstellungen ändern. Bitte vor dem Import alle Compose-Dateien in einer Konfiguration zusammenführen.")
		}
	}
	raw, err := p.importText(p.ComposeFile, MaxComposeSize)
	if err != nil {
		return err
	}
	if err := Precheck(raw); err != nil {
		return userErr(err)
	}
	p.input.Name = name
	if _, e := p.root.Lstat(".env"); !errors.Is(e, fs.ErrNotExist) {
		env, e := p.importText(".env", MaxEnvSize)
		if e != nil {
			return e
		}
		p.HasEnv = true
		p.input.Env = string(env)
	}
	files, _ := EnvFiles(raw)
	for _, file := range files {
		if file != ".env" || !p.HasEnv {
			return invalidPackage("Bitte die referenzierte .env mitliefern oder das Projekt mit export-compose.py exportieren.")
		}
	}
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	var doc map[string]any
	if dec.Decode(&doc) != nil || dec.Decode(new(any)) != io.EOF || doc["secrets"] != nil || doc["configs"] != nil {
		return invalidPackage("Bitte genau ein Compose-Dokument ohne externe Secrets oder Configs verwenden.")
	}
	services, _ := doc["services"].(map[string]any)
	p.Services = sortedKeys(services)
	definitions, _ := doc["volumes"].(map[string]any)
	var appID string
	var bindings []map[string]any
	for _, service := range p.Services {
		spec, _ := services[service].(map[string]any)
		vols, ok := spec["volumes"].([]any)
		if (!ok && spec["volumes"] != nil) || spec["volumes_from"] != nil {
			return invalidPackage("Unbekannte Volume-Angabe. Bitte das Projekt zuerst exportieren.")
		}
		for i, v := range vols {
			m, err := packageMount(v, definitions, &appID)
			if err != nil {
				return err
			}
			if m.Source == "" {
				continue
			}
			m.Service = service
			p.Mounts = append(p.Mounts, m)
			readOnly := false
			switch original := v.(type) {
			case string:
				readOnly = strings.HasSuffix(original, ":ro")
			case map[string]any:
				readOnly, _ = original["read_only"].(bool)
			}
			bind := map[string]any{"type": "bind", "target": m.Target, "read_only": readOnly, "bind": map[string]any{"create_host_path": false}}
			vols[i] = bind
			bindings = append(bindings, bind)
		}
	}
	if err := p.detectLayout(folderName); err != nil {
		return err
	}
	for i, bind := range bindings {
		source := p.Mounts[i].Source
		f, err := p.open(source)
		if err != nil {
			return err
		}
		f.Close()
		bind["source"] = "${ORAOS_DATA}/import/" + p.destination(source)
	}
	delete(doc, "volumes")
	cfg, err := json.Marshal(doc)
	if err != nil {
		return invalidPackage("Ungültige Compose-Daten.")
	}
	p.input.Compose = string(cfg)
	return nil
}

// Für die Erkennung und für die Kopie dieselbe geöffnete Quelle verwenden.
// Bei USB darf auch kein untergeordneter Mount auf ein anderes Laufwerk führen.
func (p *composePackage) open(rel string) (*os.File, error) {
	return p.sourceFile(rel, unix.O_RDONLY|unix.O_NONBLOCK)
}

func (p *composePackage) sourceFile(rel string, flags uint64) (*os.File, error) {
	how := unix.OpenHow{
		Flags:   flags | unix.O_CLOEXEC,
		Resolve: unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_BENEATH,
	}
	if p.usb {
		how.Resolve |= unix.RESOLVE_NO_XDEV
	}
	fd, err := safeopen.Open(int(p.dir.Fd()), rel, &how)
	if err != nil {
		return nil, invalidPackage("Die Daten müssen im gewählten Ordner liegen und ohne Verweise lesbar sein.")
	}
	return os.NewFile(uintptr(fd), rel), nil
}

func (p *composePackage) importText(file string, maxSize int) ([]byte, error) {
	bad := invalidPackage("Compose-Datei oder .env ist zu groß, nicht lesbar oder ein Verweis.")
	f, err := p.open(file)
	if err != nil {
		return nil, bad
	}
	defer f.Close()
	if fi, err := f.Stat(); err != nil || !fi.Mode().IsRegular() {
		return nil, bad
	}
	b, err := io.ReadAll(io.LimitReader(f, int64(maxSize)+1))
	if err != nil || len(b) > maxSize {
		return nil, bad
	}
	return b, nil
}

// Alle persistenten Quellen liegen nach dem Import unter derselben AppData.
// Fremde Hostpfade werden nie auf dem oraOS-Rechner geöffnet.
func packageMount(v any, defs map[string]any, appID *string) (ComposeImportMount, error) {
	var m ComposeImportMount
	bad := invalidPackage("Nicht unterstütztes Volume. Bitte feste Pfade oder benannte lokale Volumes ohne Sonderoptionen verwenden.")
	var source, kind string
	switch x := v.(type) {
	case string:
		a := strings.Split(x, ":")
		if len(a) < 2 || len(a) > 3 || len(a) == 3 && a[2] != "rw" && a[2] != "ro" {
			return m, bad
		}
		source, m.Target = a[0], a[1]
	case map[string]any:
		kind = str(x["type"])
		if kind == "tmpfs" {
			return m, nil
		}
		if kind != "bind" && kind != "volume" {
			return m, bad
		}
		for k, val := range x {
			switch k {
			case "source", "target", "type":
			case "read_only":
				if _, ok := val.(bool); !ok {
					return m, bad
				}
			case "bind":
				opts, ok := val.(map[string]any)
				if !ok || len(opts) > 1 || len(opts) == 1 && opts["create_host_path"] == nil {
					return m, bad
				}
			case "volume":
				if opts, ok := val.(map[string]any); !ok || len(opts) != 0 {
					return m, bad
				}
			default:
				return m, bad
			}
		}
		source, m.Target = str(x["source"]), str(x["target"])
	default:
		return m, bad
	}
	if source == "" || !strings.HasPrefix(m.Target, "/") || strings.ContainsAny(m.Target, "$\x00") || strings.ContainsAny(source, "\\\x00") || strings.Contains("/"+source+"/", "/../") {
		return m, bad
	}
	switch {
	case strings.HasPrefix(source, "/"):
		if kind == "volume" {
			return m, bad
		}
		source = path.Clean(source)
		if isTimeFile(source) {
			return ComposeImportMount{}, nil
		}
		if blockedPath(source) || source == AppDataDir {
			return m, bad
		}
		if strings.HasPrefix(source, AppDataDir+"/") {
			id, rel, _ := strings.Cut(strings.TrimPrefix(source, AppDataDir+"/"), "/")
			if *appID != "" && *appID != id || strings.Contains(id, "$") && id != "$AppID" && id != "${AppID}" {
				return m, bad
			}
			*appID = id
			m.Source = path.Join("data", rel)
		} else {
			m.Source = path.Join("binds", source)
		}
	case source == "." || strings.HasPrefix(source, "./") || kind == "bind" && !strings.HasPrefix(source, "~") && fs.ValidPath(source):
		if kind == "volume" {
			return m, bad
		}
		m.Source = path.Join("data", source)
	default:
		d, exists := defs[source]
		def, _ := d.(map[string]any)
		if !exists || kind == "bind" || !containerNameRe.MatchString(source) || def["driver_opts"] != nil || def["driver"] != nil && def["driver"] != "local" {
			return m, bad
		}
		m.Source = "volumes/" + source
	}
	if strings.Contains(m.Source, "$") || !fs.ValidPath(m.Source) {
		return m, bad
	}
	if m.Source == "data" {
		return m, invalidPackage("Der ganze Projektordner ist eingebunden. Bitte mit export-compose.py ein Exportpaket erstellen, damit alle Daten enthalten sind.")
	}
	m.directory = strings.HasPrefix(m.Source, "volumes/")
	return m, nil
}

func (p *composePackage) checkDestination(root *os.Root) error {
	for _, m := range p.Mounts {
		dst := p.destination(m.Source)
		for part := dst; part != "."; part = path.Dir(part) {
			fi, err := root.Lstat(part)
			if err != nil || !fi.IsDir() && (part != dst || !fi.Mode().IsRegular() || m.directory) {
				return invalidPackage("Daten fehlen oder sind ein Verweis. Bitte „" + m.Source + "“ im Importordner prüfen.")
			}
		}
	}
	return nil
}

// Große Pakete dürfen den Systemspeicher nicht unbemerkt füllen.
// Auch die zweite Runde prüft die Dateitypen und Verweise erneut.
func (p *composePackage) walk(ctx context.Context, visit func(string, fs.FileInfo, string) error) error {
	for _, top := range p.copyRoots() {
		fi, err := p.root.Lstat(top)
		if p.Layout != projectLayout && errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil || !fi.IsDir() && !(p.Layout == projectLayout && fi.Mode().IsRegular()) {
			return invalidPackage("Datenordner fehlt oder ist ein Verweis.")
		}
		err = fs.WalkDir(p.root.FS(), top, func(rel string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			info, err := p.root.Lstat(rel)
			if err != nil {
				return err
			}
			var target string
			switch {
			case info.IsDir():
				if p.usb || p.Layout == projectLayout {
					dir, err := p.open(rel)
					if err != nil {
						return err
					}
					dir.Close()
				}
			case info.Mode().IsRegular():
			case info.Mode()&fs.ModeSymlink != 0:
				target, err = p.root.Readlink(rel)
				if err != nil || path.IsAbs(target) || !strings.HasPrefix(path.Join(path.Dir(rel), target)+"/", top+"/") {
					return invalidPackage("Ein Verweis führt aus dem Datenordner heraus.")
				}

			default:
				return invalidPackage("Nicht unterstützte Spezialdatei im Importordner.")
			}
			return visit(rel, info, target)
		})
		if err != nil {
			return err
		}
	}
	return nil
}

func (p *composePackage) measure(ctx context.Context, available uint64) (uint64, error) {
	var total uint64
	err := p.walk(ctx, func(_ string, info fs.FileInfo, _ string) error {
		if info.Mode().IsRegular() {
			if uint64(info.Size()) > available-total {
				return svc.Conflict("no_space", "Für alle App-Daten reicht der freie Speicher nicht aus.")
			}
			total += uint64(info.Size())
		}
		return nil
	})
	return total, err
}

type importCounter struct {
	total, copied uint64
	last          int
	progress      progressFn
}

func (c *importCounter) Write(buf []byte) (int, error) {
	if uint64(len(buf)) > c.total-c.copied {
		return 0, invalidPackage("Die Datenmenge hat sich während des Imports geändert.")
	}
	c.copied += uint64(len(buf))
	if c.total > 0 {
		step := int(45 * float64(c.copied) / float64(c.total))
		if step > c.last {
			c.last = step
			c.progress(.1+float64(step)/100, "App-Daten und Volumes werden kopiert …")
		}
	}
	return len(buf), nil
}

// Importiert erst in ein privates Verzeichnis. Links entstehen zuletzt, damit
// kein späterer Eintrag durch einen zuvor kopierten Link geschrieben wird.
func (p *composePackage) copyData(ctx context.Context, stage string, counter *importCounter) error {
	dst, err := os.OpenRoot(stage)
	if err != nil {
		return err
	}
	defer dst.Close()
	var dirs, links []dirMeta
	asRoot := os.Geteuid() == 0
	err = p.walk(ctx, func(rel string, info fs.FileInfo, target string) error {
		dstRel := p.destination(rel)
		h := dataHeader(dstRel, info)
		h.Mode &= 01777
		var reader io.Reader
		switch {
		case info.IsDir():
			h.Typeflag = tar.TypeDir
		case info.Mode().IsRegular():
			f, err := p.open(rel)
			if err != nil {
				return err
			}
			defer f.Close()
			opened, err := f.Stat()
			if err != nil || !os.SameFile(info, opened) {
				return invalidPackage("Die Daten wurden während des Imports geändert.")
			}
			h.Typeflag, h.Size = tar.TypeReg, info.Size()
			reader = io.TeeReader(ctxReader{ctx: ctx, r: f}, counter)
		case info.Mode()&fs.ModeSymlink != 0:
			h.Typeflag, h.Linkname = tar.TypeSymlink, target
		default:
			return invalidPackage("Nicht unterstützte Spezialdatei im Importordner.")
		}
		return extractEntry(dst, reader, h, dstRel, asRoot, &dirs, &links)
	})
	if err != nil {
		return err
	}
	if counter.copied != counter.total {
		return invalidPackage("Die Datenmenge hat sich während des Imports geändert.")
	}
	for _, link := range links {
		if err := makeLink(dst, link.rel, link.h, asRoot); err != nil {
			return err
		}
	}
	if err := p.checkDestination(dst); err != nil {
		return err
	}
	for i := len(dirs) - 1; i >= 0; i-- {
		if err := applyMeta(filepath.Join(stage, dirs[i].rel), dirs[i].h, asRoot); err != nil {
			return err
		}
	}
	return nil
}
