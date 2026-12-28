package files

import (
	"context"
	"crypto/rand"
	"fmt"
	"os"
	"strings"
	"time"

	"golang.org/x/sys/unix"
	"oraos/internal/svc"
)

func (s *Service) reportRoot(ctx context.Context, p SyncPlan, rs syncRoots) (*syncRoot, error) {
	d, err := s.localSyncRoot(ctx, p.ReportFolder, true, false)
	if err != nil {
		return nil, err
	}
	for _, r := range rs {
		if sameDirectory(d.dir, r.dir) || within(d.host, r.host) || within(r.host, d.host) {
			d.dir.Close()
			return nil, svc.Bad("report_folder", "Den Notfallbericht in einem getrennten Ordner außerhalb von Quelle und Zielen speichern.")
		}
	}
	return d, nil
}

// Version the report so a user file or an earlier trusted checksum can never
// be replaced. Publish only after a successful sync and a durable write.
func (x *syncRun) writeReport(c syncSettings) error {
	p := c.Plan
	now := time.Now().UTC()
	var b strings.Builder
	fmt.Fprintf(&b, "oraOS · Notfallbericht / Emergency report\n%s\nPlan %q\nQuelle / Source %q\nModus / Mode %s\n", now.Format(time.RFC3339), p.Name, p.Source, p.Mode)
	for i, t := range p.Targets {
		r := x.roots[i+1]
		label := t
		if r.external {
			label = r.mount
		}
		var n int
		var size int64
		for _, e := range x.trees[i+1] {
			if e.kind == "file" {
				n++
				size += e.size
			}
		}
		fmt.Fprintf(&b, "\nZiel / Target %q\nID %q\nDateien / Files %d · %d bytes\n", label, t, n, size)
		x.jobs.mu.Lock()
		proof := x.jobs.status.proofs[t]
		x.jobs.mu.Unlock()
		if proof.count > 0 {
			fmt.Fprintf(&b, "Proberettung / Trial restore %d\n", proof.count)
		}
		if proof.hash != "" {
			fmt.Fprintf(&b, "Katalog / Catalog SHA-256 %s\n", proof.hash)
		}
	}
	b.WriteString("\nSicherung → Wiederherstellen → Datenwege → Notfallassistent. Platten anschließen, ggf. mit separatem Schlüssel öffnen. Katalog-Prüfsumme vergleichen, Vorschau prüfen und in einen neuen Ordner retten. Für einen vorhandenen Recovered-Ordner ist die Katalog-Prüfsumme nötig. Gesicherte Dateirechte nur bei passender Benutzer- und Gruppenzuordnung übernehmen. Originale behalten. Ohne Katalog ist die Vollständigkeit unbekannt.\nBackup → Restore → Data routes → Emergency assistant. Connect disks, unlock with a separate key if necessary. Compare catalog digest, inspect preview and recover into a fresh folder. An existing Recovered folder requires the catalog digest. Only restore saved permissions if user and group IDs match. Keep originals. Without a catalog completeness is unknown.\n")
	d, err := x.jobs.Folders.Files.reportRoot(x.ctx, p, x.roots)
	if err != nil {
		return err
	}
	defer d.dir.Close()
	if c.ReportKey != d.key {
		return syncChanged()
	}
	fd := int(d.dir.Fd())
	id := rand.Text()
	tmp := ".oraos-upload-" + id + ".part"
	name := "oraos-notfall-" + now.Format("20060102-150405") + "-" + id[:10] + ".txt"
	n, err := unix.Openat(fd, tmp, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0600)
	if err != nil {
		return err
	}
	f := os.NewFile(uintptr(n), tmp)
	defer f.Close()
	var st unix.Stat_t
	if err = unix.Fstat(n, &st); err != nil {
		return err
	}
	mine := func() bool {
		var current unix.Stat_t
		return unix.Fstatat(fd, tmp, &current, unix.AT_SYMLINK_NOFOLLOW) == nil && st.Ino == current.Ino && st.Dev == current.Dev && current.Nlink == 1
	}
	defer func() {
		if mine() {
			_ = unix.Unlinkat(fd, tmp, 0)
		}
	}()
	if _, err = f.WriteString(b.String()); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = x.check(); err != nil {
		return err
	}
	if !mine() || realDir(d.dir, "") != d.host {
		return syncChanged()
	}
	if err = unix.Renameat2(fd, tmp, fd, name, unix.RENAME_NOREPLACE); err != nil {
		return err
	}
	return d.dir.Sync()
}
