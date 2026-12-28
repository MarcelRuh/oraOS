package files

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/sys/unix"

	"oraos/internal/plans"
	"oraos/internal/svc"
)

// RenameMax begrenzt, wie viele Einträge auf einmal umbenannt werden.
const RenameMax = 500

// RenameRule beschreibt die neuen Namen. Angewendet wird von oben nach unten;
// die Dateiendung bleibt, solange Extension nicht gesetzt ist.
type RenameRule struct {
	// Name ersetzt den ganzen Namen (dann ist Number sinnvoll).
	Name string `json:"name"`
	// Find wird wörtlich gesucht und überall durch Replace ersetzt.
	Find       string `json:"find"`
	Replace    string `json:"replace"`
	IgnoreCase bool   `json:"ignoreCase"`
	// Case: "", "lower" oder "upper".
	Case   string `json:"case"`
	Prefix string `json:"prefix"`
	Suffix string `json:"suffix"`
	// Number hängt eine laufende Nummer an, ab Start mit mindestens Digits
	// Stellen, in der Reihenfolge der übergebenen Pfade.
	Number bool `json:"number"`
	Start  int  `json:"start"`
	Digits int  `json:"digits"`
	// Extension: Suchen/Ersetzen und Groß-/Kleinschreibung gelten auch für die
	// Dateiendung.
	Extension bool `json:"extension"`
}

// Zustände eines Eintrags in der Vorschau.
const (
	RenameOK        = "ok"
	RenameSame      = "same"
	RenameInvalid   = "invalid"
	RenameConflict  = "conflict"
	RenameProtected = "protected"
	RenameMissing   = "missing"
)

// RenameItem ist eine Zeile der Vorschau.
type RenameItem struct {
	Path   string `json:"path"`
	From   string `json:"from"`
	To     string `json:"to"`
	Folder bool   `json:"folder"`
	Status string `json:"status"`
	// Reason: Grund bei geschützten Ordnern.
	Reason string `json:"reason,omitempty"`
}

// RenamePreview zeigt die neuen Namen. Token steht für genau diesen Zustand:
// Ändert sich danach etwas im Ordner, gilt die Vorschau nicht mehr.
type RenamePreview struct {
	Items    []RenameItem `json:"items"`
	Changes  int          `json:"changes"`
	Problems int          `json:"problems"`
	Token    string       `json:"token"`
}

// Renamed ist ein umbenannter Eintrag (alter und neuer Pfad).
type Renamed struct {
	From string `json:"from"`
	To   string `json:"to"`
}

func (r RenameRule) check() error {
	for _, v := range []string{r.Name, r.Find, r.Replace, r.Prefix, r.Suffix} {
		if len(v) > 255 || !utf8.ValidString(v) || strings.ContainsFunc(v, func(c rune) bool { return c == '/' || c < 0x20 || c == 0x7f }) {
			return svc.Bad("invalid_rule", "Die Texte dürfen kein „/“ und keine Steuerzeichen enthalten (höchstens 255 Bytes).")
		}
	}
	if r.Case != "" && r.Case != "lower" && r.Case != "upper" {
		return svc.Bad("invalid_rule", "Unbekannte Groß-/Kleinschreibung.")
	}
	if r.Number && (r.Start < 0 || r.Start > 1_000_000 || r.Digits < 0 || r.Digits > 9) {
		return svc.Bad("invalid_rule", "Die Nummer beginnt bei 0 bis 1.000.000 und hat höchstens 9 Stellen.")
	}
	return nil
}

// splitName trennt die Dateiendung ab; Ordner und „.name“ haben keine.
func splitName(name string, dir bool) (base, ext string) {
	if !dir {
		ext = path.Ext(name)
		for _, double := range []string{".tar.gz", ".tar.xz", ".tar.zst", ".tar.bz2"} {
			if n := len(name) - len(double); n > 0 && strings.EqualFold(name[n:], double) {
				ext = name[n:]
			}
		}
		if ext == name || ext == "." {
			ext = ""
		}
	}
	return name[:len(name)-len(ext)], ext
}

// apply liefert den neuen Namen des i-ten Eintrags.
func (r RenameRule) apply(name string, dir bool, i int) string {
	base, ext := splitName(name, dir)
	change := func(v string) string {
		if r.Find != "" {
			v = replaceAll(v, r.Find, r.Replace, r.IgnoreCase)
		}
		switch r.Case {
		case "lower":
			v = strings.ToLower(v)
		case "upper":
			v = strings.ToUpper(v)
		}
		return v
	}
	if r.Name != "" {
		base = r.Name
	}
	if r.Extension && r.Name == "" {
		base, ext = splitName(change(base+ext), dir)
	} else {
		base = change(base)
		if r.Extension {
			ext = change(ext)
		}
	}
	base = r.Prefix + base + r.Suffix
	if r.Number {
		n := fmt.Sprintf("%0*d", r.Digits, r.Start+i)
		if base != "" {
			n = " " + n
			if strings.HasSuffix(base, " ") || strings.HasSuffix(base, "_") || strings.HasSuffix(base, "-") {
				n = n[1:]
			}
		}
		base += n
	}
	return base + ext
}

func replaceAll(s, find, repl string, fold bool) string {
	if !fold {
		return strings.ReplaceAll(s, find, repl)
	}
	// Zeichenweise vergleichen: Groß- und Kleinbuchstaben können verschieden
	// viele Bytes haben.
	src, f := []rune(s), []rune(find)
	var b strings.Builder
	for i := 0; i < len(src); {
		if i+len(f) <= len(src) && strings.EqualFold(string(src[i:i+len(f)]), find) {
			b.WriteString(repl)
			i += len(f)
			continue
		}
		b.WriteRune(src[i])
		i++
	}
	return b.String()
}

// renamePlan ist eine Vorschau mit dem geöffneten Ordner und dem Zustand, auf
// dem sie beruht.
type renamePlan struct {
	RenamePreview
	parent string
	dir    *os.File
	refs   []fileRef
}

func (s *Service) planRename(ctx context.Context, paths []string, rule RenameRule) (*renamePlan, error) {
	if err := rule.check(); err != nil {
		return nil, err
	}
	if len(paths) == 0 || len(paths) > RenameMax {
		return nil, svc.Bad("too_many_items", fmt.Sprintf("Wähle 1 bis %d Einträge aus.", RenameMax))
	}
	parent := ""
	for i, p := range paths {
		if !validPath(p) || path.Clean(p) != p || p == "/" {
			return nil, svc.Bad("bad_path", "Ungültiger Pfad.")
		}
		if i == 0 {
			parent = path.Dir(p)
		} else if path.Dir(p) != parent {
			return nil, svc.Bad("different_folders", "Alle Einträge müssen im selben Ordner liegen.")
		}
	}
	r, d, err := s.directory(ctx, parent)
	if err != nil {
		return nil, err
	}
	pl := &renamePlan{parent: parent, dir: d, refs: make([]fileRef, len(paths))}
	fd := int(d.Fd())
	var pst unix.Stat_t
	if err := unix.Fstat(fd, &pst); err != nil {
		d.Close()
		return nil, mapErr(err)
	}
	host := realDir(d, r.host)
	// Einmal für alle: Das Nachsehen fragt Apps und Speicher ab.
	prot := s.protected(ctx, r)
	shared := &Service{Protected: func(context.Context) map[string]string { return prot }}
	guard := func(name string, st unix.Stat_t) error {
		return shared.guard(ctx, &target{r: r, rel: name, dir: d, name: name, parent: pst, st: st, host: filepath.Join(host, name)}, false)
	}
	sources, targets := map[string]bool{}, map[string]int{}
	sum := sha256.New()
	fmt.Fprintf(sum, "%d %d %q %+v\n", pst.Dev, pst.Ino, parent, rule)
	for i, p := range paths {
		name := path.Base(p)
		if sources[name] {
			d.Close()
			return nil, svc.Bad("duplicate_item", "Ein Eintrag ist doppelt ausgewählt.")
		}
		sources[name] = true
		it := RenameItem{Path: p, From: name, To: name, Status: RenameOK}
		var st unix.Stat_t
		if err := unix.Fstatat(fd, name, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
			it.Status = RenameMissing
		} else {
			it.Folder = st.Mode&unix.S_IFMT == unix.S_IFDIR
			it.To = rule.apply(name, it.Folder, i)
			pl.refs[i] = ref(name, st)
			switch {
			case it.To == name:
				it.Status = RenameSame
			case !ValidName(it.To):
				it.Status = RenameInvalid
			case reserved(name), reserved(it.To), temporaryEntry(it.To), r.offlineAt(d, parent, it.To):
				it.Status = RenameProtected
			default:
				if err := guard(name, st); err != nil {
					it.Status = RenameProtected
					var se *svc.Error
					if errors.As(err, &se) {
						it.Reason = se.Message
					}
				}
			}
		}
		targets[it.To]++
		pl.Items = append(pl.Items, it)
	}
	for i := range pl.Items {
		it := &pl.Items[i]
		if it.Status == RenameOK {
			var st unix.Stat_t
			// Ein Name, den ein anderer ausgewählter Eintrag gerade frei macht,
			// ist kein Konflikt.
			if targets[it.To] > 1 || !sources[it.To] && !errors.Is(unix.Fstatat(fd, it.To, &st, unix.AT_SYMLINK_NOFOLLOW), unix.ENOENT) {
				it.Status = RenameConflict
			}
		}
		switch it.Status {
		case RenameOK:
			pl.Changes++
		case RenameSame:
		default:
			pl.Problems++
		}
		fmt.Fprintf(sum, "%q %q %s %d %d\n", it.From, it.To, it.Status, pl.refs[i].dev, pl.refs[i].ino)
	}
	pl.Token = hex.EncodeToString(sum.Sum(nil))
	return pl, nil
}

// PreviewRename zeigt, wie die Einträge paths nach der Regel heißen würden.
func (s *Service) PreviewRename(ctx context.Context, paths []string, rule RenameRule) (RenamePreview, error) {
	pl, err := s.planRename(ctx, paths, rule)
	if err != nil {
		return RenamePreview{Items: []RenameItem{}}, err
	}
	pl.dir.Close()
	return pl.RenamePreview, nil
}

// RenameMany benennt die Einträge um wie in der Vorschau mit diesem Token.
// Vorhandenes wird nie überschrieben. Scheitert ein Schritt, werden die
// vorherigen zurückgenommen.
func (s *Service) RenameMany(ctx context.Context, a plans.Actor, paths []string, rule RenameRule, token string) ([]Renamed, error) {
	pl, err := s.planRename(ctx, paths, rule)
	if err != nil {
		return nil, err
	}
	defer pl.dir.Close()
	if subtle.ConstantTimeCompare([]byte(token), []byte(pl.Token)) != 1 {
		return nil, svc.Conflict("preview_outdated", "Im Ordner hat sich etwas geändert. Bitte sieh dir die Vorschau noch einmal an.")
	}
	if pl.Problems > 0 {
		return nil, svc.Conflict("rename_problems", "Einige Namen sind nicht möglich. Ändere die Regel oder nimm diese Einträge aus der Auswahl.")
	}
	out, err := pl.run()
	detail := map[string]any{"folder": pl.parent, "count": len(out)}
	var some []string
	for _, v := range out[:min(len(out), 20)] {
		some = append(some, path.Base(v.From)+" → "+path.Base(v.To))
	}
	detail["names"] = some
	s.audit(context.WithoutCancel(ctx), a, "files.rename_many", err, detail)
	return out, err
}

type renameStep struct {
	at       int    // Eintrag in Items
	from, to string // tatsächlicher Schritt, evtl. über einen Zwischennamen
}

// run führt den geprüften Plan aus. Einmal begonnen, wird nicht mehr wegen
// einer geschlossenen Seite abgebrochen.
func (pl *renamePlan) run() ([]Renamed, error) {
	fd := int(pl.dir.Fd())
	current := map[string]int{} // noch belegte alte Namen
	var pending []int
	for i, it := range pl.Items {
		if it.Status == RenameOK {
			current[it.From] = i
			pending = append(pending, i)
		}
	}
	name := make([]string, len(pl.Items)) // wie der Eintrag gerade heißt
	for i, it := range pl.Items {
		name[i] = it.From
	}
	var done []renameStep
	step := func(i int, to string) error {
		var st unix.Stat_t
		if err := unix.Fstatat(fd, name[i], &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
			return err
		}
		if f := pl.refs[i]; st.Dev != f.dev || st.Ino != f.ino {
			return fileChanged()
		}
		if err := renameNoReplace(fd, name[i], to); err != nil {
			return err
		}
		done = append(done, renameStep{i, name[i], to})
		delete(current, name[i])
		name[i] = to
		return nil
	}
	for len(pending) > 0 {
		var wait []int
		for _, i := range pending {
			to := pl.Items[i].To
			if _, taken := current[to]; taken {
				wait = append(wait, i)
				continue
			}
			if err := step(i, to); err != nil {
				return pl.undo(done, err)
			}
		}
		if len(wait) == len(pending) {
			// Nur noch Tausch im Kreis (a → b, b → a): einen Namen über einen
			// erkennbaren Zwischennamen frei machen.
			i := wait[0]
			if err := step(i, betweenName(pl.Items[i].From)); err != nil {
				return pl.undo(done, err)
			}
		}
		pending = wait
	}
	out := make([]Renamed, 0, pl.Changes)
	for _, it := range pl.Items {
		if it.Status == RenameOK {
			out = append(out, Renamed{it.Path, path.Join(pl.parent, it.To)})
		}
	}
	return out, nil
}

// undo nimmt die Schritte rückwärts zurück. Was sich nicht zurücknehmen lässt,
// kommt als umbenannt zurück, damit der Aufrufer es anzeigen kann.
func (pl *renamePlan) undo(done []renameStep, cause error) ([]Renamed, error) {
	fd := int(pl.dir.Fd())
	left := map[int]string{}
	for k := len(done) - 1; k >= 0; k-- {
		st := done[k]
		if _, stuck := left[st.at]; stuck {
			continue
		}
		if renameNoReplace(fd, st.to, st.from) != nil {
			left[st.at] = st.to
		}
	}
	if len(left) == 0 {
		return nil, mapErr(cause)
	}
	var out []Renamed
	for i, it := range pl.Items {
		if to, ok := left[i]; ok {
			out = append(out, Renamed{it.Path, path.Join(pl.parent, to)})
		}
	}
	return out, svc.Conflict("rename_partial", "Umbenennen abgebrochen. "+strconv.Itoa(len(out))+" Einträge haben schon einen neuen Namen, z. B. „"+path.Base(out[0].To)+"“. Es ging nichts verloren.")
}

// betweenName: Nach einem Stromausfall mitten im Tausch bleibt der alte Name
// erkennbar.
func betweenName(name string) string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	for len(name) > 200 {
		_, n := utf8.DecodeLastRuneInString(name)
		name = name[:len(name)-n]
	}
	return name + ".umbenennen-" + hex.EncodeToString(b)
}
