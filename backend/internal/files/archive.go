package files

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"regexp"
	"strings"
	"time"

	"golang.org/x/sys/unix"
	"oraos/internal/backupcrypt"
	"oraos/internal/backupdest"
	"oraos/internal/svc"
)

var folderFile = regexp.MustCompile(`^oraos-files-[0-9]{8}-[0-9]{6}-[a-f0-9]{16}\.tar\.gz(\.age)?$`)

func (j *FolderJobs) target(ctx context.Context, folder string, create bool) (*os.Root, error) {
	if backupdest.External(folder) {
		return backupdest.Open(folder, create)
	}
	_, d, err := j.Files.directory(ctx, folder)
	if err != nil {
		return nil, err
	}
	defer d.Close()
	return os.OpenRoot(fmt.Sprintf("/proc/self/fd/%d", d.Fd()))
}

func (j *FolderJobs) Archives(ctx context.Context, folder string) ([]SizeEntry, error) {
	items := []SizeEntry{}
	root, err := j.target(ctx, folder, false)
	if errors.Is(err, os.ErrNotExist) {
		return items, nil
	}
	if err != nil {
		return nil, err
	}
	defer root.Close()
	d, err := root.Open(".")
	if err != nil {
		return nil, err
	}
	defer d.Close()
	for {
		names, err := d.Readdirnames(256)
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		for _, n := range names {
			if !folderFile.MatchString(n) {
				continue
			}
			st, err := root.Lstat(n)
			if err == nil && st.Mode().IsRegular() {
				items = append(items, SizeEntry{n, st.Size()})
			}
		}
	}
	return items, nil
}

// Beim Schreiben in regelmäßigen Abständen Platz für das laufende System
// freihalten. Das gilt auch beim Entpacken stark komprimierter Archive.
type spaceWriter struct {
	file *os.File
	left int
}

func (s *spaceWriter) Write(b []byte) (int, error) {
	const step = 4 << 20
	if len(b) > s.left {
		var stat unix.Statfs_t
		if err := unix.Fstatfs(int(s.file.Fd()), &stat); err != nil {
			return 0, err
		}
		if !enoughSpace(stat, max(step, len(b))) {
			return 0, svc.Conflict("folder_space", "Zu wenig Platz am Ziel. Bis zu 1 GiB bleiben als Reserve frei.")
		}
		s.left = step
	}
	s.left -= len(b)
	return s.file.Write(b)
}

func enoughSpace(stat unix.Statfs_t, n int) bool {
	if stat.Bsize <= 0 {
		return false
	}
	block := uint64(stat.Bsize)
	reserve := min(uint64(1<<30)/block, stat.Blocks/20)
	return stat.Bavail >= reserve+(uint64(n)+block-1)/block
}

func (j *FolderJobs) writeArchive(ctx context.Context, plan FolderPlan) (string, error) {
	dest, err := j.target(ctx, plan.Folder, true)
	if err != nil {
		return "", err
	}
	defer dest.Close()
	dst, err := dest.Open(".")
	if err != nil {
		return "", err
	}
	defer dst.Close()
	protect, err := j.Crypt.Plan(ctx)
	if err != nil {
		return "", err
	}
	name := fmt.Sprintf("oraos-files-%s-%x.tar.gz%s", time.Now().UTC().Format("20060102-150405"), randBytes(), protect.Ext())
	tmp := "." + name + ".part"
	f, err := dest.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		return "", err
	}
	defer func() {
		if f != nil {
			_ = f.Close()
		}
		_ = dest.Remove(tmp)
	}()
	sink, err := backupdest.ArchiveWriter(plan.Folder, &spaceWriter{file: f})
	if err != nil {
		return "", err
	}
	enc, err := protect.Writer(sink)
	if err != nil {
		return "", err
	}
	zip, _ := gzip.NewWriterLevel(enc, gzip.BestSpeed)
	tw := tar.NewWriter(zip)
	for i, p := range plan.Paths {
		if err = j.writeSource(ctx, tw, dst, p, i); err != nil {
			break
		}
	}
	err = errors.Join(err, tw.Close(), zip.Close(), enc.Close(), f.Sync())
	if err != nil {
		return "", err
	}
	// Auch die letzte verschlüsselte Nachricht und die gzip-Prüfsumme prüfen.
	f, err = backupdest.Readback(dest, tmp, f)
	if err != nil {
		return "", err
	}
	if _, err = f.Seek(0, 0); err != nil {
		return "", err
	}
	if err = j.unpack(ctx, f, protect.Encrypted(), nil); err != nil {
		return "", err
	}
	if err = f.Close(); err != nil {
		return "", err
	}
	if err = dest.Rename(tmp, name); err != nil {
		return "", err
	}
	return name, dst.Sync()
}
func randBytes() []byte { b := make([]byte, 8); _, _ = rand.Read(b); return b }

func (j *FolderJobs) writeSource(ctx context.Context, tw *tar.Writer, target *os.File, p string, i int) error {
	r, d, err := j.Files.directory(ctx, p)
	if err != nil {
		return err
	}
	defer d.Close()
	release, err := j.Files.Transfer(ctx, d, target)
	if err != nil {
		return err
	}
	defer release()
	from, to := realDir(d, ""), realDir(target, "")
	if from == "" || to == "" || within(to, from) {
		return svc.Bad("overlap", "Das Ziel darf nicht im Quellordner liegen.")
	}
	base := fmt.Sprintf("%02d-%s", i+1, path.Base(path.Clean(p)))
	if len(base) > 255 {
		base = fmt.Sprintf("%02d", i+1)
	}
	if err = tw.WriteHeader(&tar.Header{Name: base + "/", Mode: 0700, Typeflag: tar.TypeDir}); err != nil {
		return err
	}
	targetStat, err := target.Stat()
	if err != nil {
		return err
	}
	_, err = visitTree(ctx, r, p, d, "", func(parent *os.File, n, rel string, st unix.Stat_t, dir bool) error {
		h := &tar.Header{Name: path.Join(base, rel), Mode: 0600, ModTime: time.Unix(st.Mtim.Sec, st.Mtim.Nsec), Size: st.Size, Typeflag: tar.TypeReg}
		if dir {
			// Auch ein Bind-Mount des Ziels darf nicht mitgesichert werden.
			if fi, e := os.Stat(fmt.Sprintf("/proc/self/fd/%d/%s", parent.Fd(), n)); e != nil || os.SameFile(fi, targetStat) {
				return svc.Bad("overlap", "Das Sicherungsziel ist im Quellordner eingebunden oder nicht mehr erreichbar.")
			}
			h.Name += "/"
			h.Size = 0
			h.Mode = 0700
			h.Typeflag = tar.TypeDir
			return tw.WriteHeader(h)
		}
		if e := tw.WriteHeader(h); e != nil {
			return e
		}
		return ref(n, st).copyTo(ctx, parent, tw)
	})
	return err
}

type restoreTree struct {
	*os.Root
	parent unix.Stat_t
}

func (j *FolderJobs) unpack(ctx context.Context, f *os.File, encrypted bool, out *restoreTree) error {
	src, err := j.Crypt.Open(svc.ContextReader(ctx, f))
	if err != nil {
		return err
	}
	if src.Encrypted != encrypted {
		return os.ErrInvalid
	}
	gz, err := gzip.NewReader(src)
	if err != nil {
		return err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	entries := 0
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		entries++
		name := strings.TrimSuffix(h.Name, "/")
		if !fs.ValidPath(name) || name == "." || strings.ContainsRune(name, 0) {
			return os.ErrInvalid
		}
		switch h.Typeflag {
		case tar.TypeDir:
			if out != nil {
				if err = out.Mkdir(name, 0700); err != nil {
					return err
				}
				if j.Files.Chown {
					if err = out.Chown(name, int(out.parent.Uid), int(out.parent.Gid)); err != nil {
						return err
					}
				}
				if err = out.Chmod(name, os.FileMode(out.parent.Mode&0777|0700)); err != nil {
					return err
				}
			}
		case tar.TypeReg:
			if out == nil {
				continue
			}
			w, err := out.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
			if err != nil {
				return err
			}
			_, err = io.CopyN(&spaceWriter{file: w}, tr, h.Size)
			if err == nil && j.Files.Chown {
				err = w.Chown(int(out.parent.Uid), int(out.parent.Gid))
			}
			if err == nil {
				err = w.Chmod(os.FileMode(out.parent.Mode&0666 | 0600))
			}
			if err == nil {
				err = w.Sync()
			}
			if err = errors.Join(err, w.Close()); err != nil {
				return err
			}
			if !h.ModTime.IsZero() {
				if err = out.Chtimes(name, h.ModTime, h.ModTime); err != nil {
					return err
				}
			}
		default:
			return os.ErrInvalid
		}
	}
	// Auch ein leerer Quellordner hat einen eigenen Verzeichniseintrag.
	if entries == 0 {
		return os.ErrInvalid
	}
	if _, err = io.Copy(io.Discard, gz); err != nil {
		return err
	}
	return src.Finish()
}

// Ausschließlich in einen neuen, privaten Ordner entpacken. Kein vorhandener
// Eintrag wird überschrieben, auch bei einer wiederholten Wiederherstellung.
func (j *FolderJobs) restore(ctx context.Context, folder, name, dest string) (string, error) {
	return j.restoreInto(ctx, folder, name, dest, false)
}

// Test the published file via the same read and extraction path as recovery.
// In test mode the temporary tree lives under the private service directory
// and is never published, including when extraction or cleanup fails.
func (j *FolderJobs) restoreInto(ctx context.Context, folder, name, dest string, test bool) (result string, retErr error) {
	if !folderFile.MatchString(name) {
		return "", badName()
	}
	src, err := j.target(ctx, folder, false)
	if err != nil {
		return "", err
	}
	defer src.Close()
	f, err := src.OpenFile(name, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return "", err
	}
	defer f.Close()
	if st, e := f.Stat(); e != nil || !st.Mode().IsRegular() {
		return "", badName()
	}
	var out *os.Root
	if test {
		if j.Crypt == nil || !path.IsAbs(j.Crypt.Path) {
			return "", os.ErrInvalid
		}
		out, err = os.OpenRoot(path.Dir(j.Crypt.Path))
	} else {
		out, err = j.targetLocal(ctx, dest)
	}
	if err != nil {
		return "", err
	}
	defer out.Close()
	d, err := out.Open(".")
	if err != nil {
		return "", err
	}
	defer d.Close()
	release, err := j.Files.Transfer(ctx, f, d)
	if err != nil {
		return "", err
	}
	defer release()
	tree := &restoreTree{}
	if err = unix.Fstat(int(d.Fd()), &tree.parent); err != nil {
		return "", err
	}
	tmp := fmt.Sprintf(".oraos-restore-%x", randBytes())
	if test {
		tmp = fmt.Sprintf(".oraos-test-%x", randBytes())
		tree.parent.Mode = 0700
	}
	if err = out.Mkdir(tmp, 0700); err != nil {
		return "", err
	}
	defer func() {
		if e := out.RemoveAll(tmp); e != nil && test {
			retErr = errors.Join(retErr, e)
		}
	}()
	fresh, err := out.OpenRoot(tmp)
	if err != nil {
		return "", err
	}
	tree.Root = fresh
	err = j.unpack(ctx, f, strings.HasSuffix(name, backupcrypt.Ext), tree)
	fresh.Close()
	if err != nil {
		return "", err
	}
	if test {
		return "", nil
	}
	if err = j.Files.adoptDir(int(d.Fd()), tmp, &tree.parent); err != nil {
		return "", err
	}
	final, err := placeNoReplace(int(d.Fd()), tmp, "Wiederhergestellt-"+name[12:27])
	if err != nil {
		return "", err
	}
	return path.Join(dest, final), d.Sync()
}
func (j *FolderJobs) targetLocal(ctx context.Context, p string) (*os.Root, error) {
	if backupdest.External(p) {
		return nil, svc.Bad("local_only", "Bitte einen lokalen Zielordner wählen.")
	}
	return j.target(ctx, p, false)
}
