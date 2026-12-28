package files

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"slices"
	"strings"
	"time"

	"golang.org/x/sys/unix"
	"oraos/internal/svc"
)

// The same source inventory goes to every disk, including in spread mode.
// There are no host paths, SQL statements or recovery instructions on disk.
const catalogName = "oraos-catalog-v1.jsonl.gz"
const catalogLimit = 128 << 20
const catalogRawLimit = 1 << 30

// Match the reader's decompression cap, even for highly repetitive ACLs.
// Reaching the limit exactly leaves no room for the reader to verify EOF.
type catalogWriter struct {
	out       io.Writer
	remaining int64
}

func (w *catalogWriter) Write(b []byte) (int, error) {
	if int64(len(b)) >= w.remaining {
		return 0, svc.Bad("sync_size", "Dateikatalog zu groß. Bitte kleinere Teilordner auswählen.")
	}
	n, err := w.out.Write(b)
	w.remaining -= int64(n)
	return n, err
}

type manifest struct {
	stamp  int64
	digest string
	data   []byte
}
type catalogHeader struct {
	Version int   `json:"version"`
	Stamp   int64 `json:"stamp"`
}
type catalogRow struct {
	Permissions *filePermissions `json:"permissions,omitempty"`
	Path        string           `json:"path"`
	SHA256      string           `json:"sha256"`
	Bytes       int64            `json:"bytes"`
}

func (x *syncRun) snapshot() (*manifest, error) {
	var buf bytes.Buffer
	out, _ := gzip.NewWriterLevel(&buf, gzip.BestSpeed)
	out.Name = "oraos-catalog-v1.jsonl"
	enc := json.NewEncoder(&catalogWriter{out: out, remaining: catalogRawLimit})
	now := time.Now().Unix()
	if err := enc.Encode(catalogHeader{1, now}); err != nil {
		return nil, err
	}
	accounts := accountCache{}
	for _, name := range slices.Sorted(maps.Keys(x.trees[0])) {
		e := x.trees[0][name]
		if e.kind != "file" && !(x.plan.Permissions && e.kind == "dir") {
			continue
		}
		if err := x.check(); err != nil {
			return nil, err
		}
		row := catalogRow{Path: name, SHA256: e.hash, Bytes: e.size}
		if x.plan.Permissions {
			rights, err := e.capturePermissions(x.roots[0])
			if err != nil {
				return nil, err
			}
			if rights.Directory {
				row.Bytes = 0
				row.SHA256 = ""
			}
			rights.AccountHash, _, err = accounts.fingerprint(rights)
			if err != nil {
				return nil, err
			}
			row.Permissions = rights
		}
		if err := enc.Encode(row); err != nil {
			return nil, err
		}
		if buf.Len() > catalogLimit {
			return nil, svc.Bad("sync_size", "Dateikatalog zu groß. Bitte kleinere Teilordner auswählen.")
		}
	}
	if err := out.Close(); err != nil {
		return nil, err
	}
	if buf.Len() > catalogLimit {
		return nil, svc.Bad("sync_size", "Dateikatalog zu groß. Bitte kleinere Teilordner auswählen.")
	}
	return &manifest{now, fmt.Sprintf("%x", sha256.Sum256(buf.Bytes())), buf.Bytes()}, nil
}

// Keep successful runs apart from the source inventory refreshed by previews.
// Limit both the number and total stored size of snapshots for this plan.
func (m *manifest) save(ctx context.Context, tx *sql.Tx, key string) error {
	_, err := tx.ExecContext(ctx, "INSERT OR REPLACE INTO sync_snapshots(plan,stamp,digest,manifest) VALUES(?,?,?,?)", key, m.stamp, m.digest, m.data)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `DELETE FROM sync_snapshots WHERE plan=? AND stamp IN (
  SELECT stamp FROM (SELECT stamp,row_number() OVER (ORDER BY stamp DESC) AS n,
    sum(length(manifest)) OVER (ORDER BY stamp DESC) AS total FROM sync_snapshots WHERE plan=?)
  WHERE n>30 OR total>?)`, key, key, 256<<20)
	return err
}

func (x *syncRun) historical(c syncSettings, at int64) (*manifest, error) {
	db, err := x.jobs.Folders.Files.Store.SyncHistory(x.ctx)
	if err != nil {
		return nil, err
	}
	m := &manifest{}
	err = db.QueryRowContext(x.ctx, "SELECT stamp,digest,manifest FROM sync_snapshots WHERE plan=? AND (?=0 OR stamp<=?) ORDER BY stamp DESC LIMIT 1", inventoryKey(c), at, at).Scan(&m.stamp, &m.digest, &m.data)
	if errors.Is(err, sql.ErrNoRows) {
		if at == 0 {
			return nil, nil
		}
		return nil, svc.Conflict("sync_snapshot", "Für diesen Zeitpunkt gibt es keinen gespeicherten Abgleich. Bitte einen späteren Stand wählen.")
	}
	return m, err
}

// Authenticate bytes first. Never use a digest supplied by the removable disk.
func (m *manifest) each(ctx context.Context, visit func(inventoryFile) error) error {
	return m.readRows(ctx, visit, nil)
}
func (m *manifest) readRows(ctx context.Context, visit func(inventoryFile) error, s *selection) error {
	var remember func(string, *filePermissions) error
	if s != nil {
		remember = s.remember
	}
	return m.scanRows(ctx, visit, remember)
}

func (m *manifest) scanRows(ctx context.Context, visit func(inventoryFile) error, rights func(string, *filePermissions) error) error {
	if len(m.data) > catalogLimit || fmt.Sprintf("%x", sha256.Sum256(m.data)) != m.digest {
		return syncStale()
	}
	in, err := gzip.NewReader(bytes.NewReader(m.data))
	if err != nil {
		return syncStale()
	}
	defer in.Close()
	limit := &io.LimitedReader{R: in, N: catalogRawLimit}
	scanner := bufio.NewScanner(limit)
	scanner.Buffer(nil, 512<<10)
	var h catalogHeader
	if !scanner.Scan() || json.Unmarshal(scanner.Bytes(), &h) != nil || h.Version != 1 || h.Stamp <= 0 || m.stamp != 0 && h.Stamp != m.stamp {
		return syncStale()
	}
	m.stamp = h.Stamp
	last := ""
	count := 0
	for scanner.Scan() {
		if err = ctx.Err(); err != nil {
			return err
		}
		count++
		var row catalogRow
		if count > 2000000 || json.Unmarshal(scanner.Bytes(), &row) != nil || row.Path <= last || !fs.ValidPath(row.Path) || row.Path == "." || len(row.Path) >= 4096 || strings.ContainsRune(row.Path, 0) || row.Bytes < 0 {
			return syncStale()
		}
		for part := range strings.SplitSeq(row.Path, "/") {
			if reserved(part) || temporaryEntry(part) || part == ".zfs" {
				return syncStale()
			}
		}
		last = row.Path
		if row.Permissions != nil {
			if !row.Permissions.valid() {
				return syncStale()
			}
			if rights != nil {
				if err := rights(row.Path, row.Permissions); err != nil {
					return err
				}
			}
			if row.Permissions.Directory {
				if row.SHA256 != "" || row.Bytes != 0 {
					return syncStale()
				}
				continue
			}
		}
		if len(row.SHA256) != 64 {
			return syncStale()
		}
		if err = visit(inventoryFile{row.Path, row.SHA256, row.Bytes}); err != nil {
			return err
		}
	}
	if limit.N == 0 {
		return syncStale()
	}
	return scanner.Err()
}

func readManifest(ctx context.Context, bin *os.File, name, expected string) (*manifest, error) {
	fd := int(bin.Fd())
	var st unix.Stat_t
	if err := unix.Fstatat(fd, name, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return nil, err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG || st.Size <= 0 || st.Size > catalogLimit || st.Dev != devOf(bin) || st.Nlink != 1 || st.Uid != uint32(os.Geteuid()) || st.Mode&0077 != 0 {
		return nil, syncChanged()
	}
	h := sha256.New()
	file := ref(name, st)
	if err := file.copyTo(ctx, bin, h); err != nil {
		return nil, err
	}
	digest := fmt.Sprintf("%x", h.Sum(nil))
	if expected != digest {
		return nil, svc.Conflict("sync_catalog_hash", "Prüfsumme des Plattenkatalogs stimmt nicht mit dem Bericht überein.")
	}
	// Only allocate for a matching disk catalog. each rechecks the digest
	// of the second read before any entries are used.
	var b bytes.Buffer
	b.Grow(int(st.Size))
	if err := file.copyTo(ctx, bin, &b); err != nil {
		return nil, err
	}
	return &manifest{digest: digest, data: b.Bytes()}, nil
}

func ownsCatalog(fd int, st unix.Stat_t) bool {
	in, err := unix.Openat(fd, catalogName, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return false
	}
	f := os.NewFile(uintptr(in), catalogName)
	defer f.Close()
	var now unix.Stat_t
	if unix.Fstat(in, &now) != nil || st.Dev != now.Dev || st.Ino != now.Ino {
		return false
	}
	gz, err := gzip.NewReader(io.LimitReader(f, 1024))
	if err != nil {
		return false
	}
	defer gz.Close()
	return gz.Name == "oraos-catalog-v1.jsonl"
}

// Publish a verified file atomically. The reserved slot is inside the private
// metadata directory and is not part of any mirror, restore, or trash listing.
func (m *manifest) publish(ctx context.Context, r *syncRoot) error {
	bin, err := r.bin(true)
	if err != nil {
		return err
	}
	defer bin.Close()
	fd := int(bin.Fd())
	tmp := ".catalog-" + rand.Text()
	out, err := unix.Openat(fd, tmp, unix.O_CREAT|unix.O_EXCL|unix.O_WRONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
	if err != nil {
		return err
	}
	f := os.NewFile(uintptr(out), tmp)
	defer f.Close()
	defer unix.Unlinkat(fd, tmp, 0)
	if _, err = f.Write(m.data); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	var tmpStat unix.Stat_t
	if err = unix.Fstat(int(f.Fd()), &tmpStat); err != nil {
		return err
	}
	h := sha256.New()
	if err = ref(tmp, tmpStat).copyTo(ctx, bin, h); err != nil {
		return err
	}
	if fmt.Sprintf("%x", h.Sum(nil)) != m.digest {
		return syncChanged()
	}
	if realDir(bin, "") != path.Join(r.host, TrashDir) {
		return syncChanged()
	}
	var st unix.Stat_t
	err = unix.Fstatat(fd, catalogName, &st, unix.AT_SYMLINK_NOFOLLOW)
	if errors.Is(err, unix.ENOENT) {
		err = unix.Renameat2(fd, tmp, fd, catalogName, unix.RENAME_NOREPLACE)
	} else if err == nil {
		if st.Mode&unix.S_IFMT != unix.S_IFREG || st.Nlink != 1 || st.Uid != uint32(os.Geteuid()) || st.Mode&0077 != 0 || !ownsCatalog(fd, st) {
			return syncChanged()
		}
		err = unix.Renameat(fd, tmp, fd, catalogName)
	}
	if err != nil {
		return err
	}
	if err = bin.Sync(); err != nil {
		return err
	}
	return r.dir.Sync()
}
