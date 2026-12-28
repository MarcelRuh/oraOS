#!/usr/bin/env python3
"""Zeigt und bereinigt Build-Dateien von oraOS. Aufruf meist über Makefile:

  make clean-list                  Einträge, Reste und Speicherbedarf anzeigen
  make clean-list ITEMS=build/alt  Inhalt eines Ordners anzeigen
  make clean-select ITEMS="…"      Vorschau einer Auswahl, mit YES=1 löschen
  make clean                       nur bekannte Build-Ergebnisse löschen

Gelöscht wird nur in BUILD_DIR und DIST_DIR sowie in Arbeitsordnern
abgebrochener Builds. Prüf-, Paket-, Pi-, ISO-Builds und Pakettests legen eine Kennung ab und
halten eine Sperre auf den Ordner, bis ihr letzter Prozess endet. Gültige Kennung
ohne Sperre heißt: Rest nach SIGKILL oder Stromausfall. Im Zweifel bleibt alles
stehen und der Grund wird genannt.
"""
import argparse
import contextlib
import errno
import fcntl
import os
import pwd
import re
import shlex
import stat
import subprocess
import sys
import time

ROOT = os.path.realpath(os.path.join(os.path.dirname(os.path.abspath(__file__)), '..', '..'))
SCRIPT = os.path.join(ROOT, 'scripts', 'dev', 'cleanup.py')
MARKER = '.oraos-work'
TESTVM = '.oraos-testvm'
RECENT = 600  # Sekunden: So lange gilt eine Datei als Teil laufender Arbeit.
LEFTOVER = re.compile(r'oraos-build\.[0-9A-Za-z]{8}|\.?oraos-iso-[0-9A-Za-z]{6}|\.pi-[0-9A-Za-z]{8}|oraos-chroot-[0-9A-Za-z]{6}([0-9A-Za-z]{2})?')
IMAGES = ('.ext4', '.img', '.iso', '.qcow2', '.raw', '.vmdk')
VERSION = r'[0-9][0-9A-Za-z.+~-]*'
KNOWN = {
    'BUILD_DIR': re.compile(r'(arm64/)?orad'),
    'DIST_DIR': re.compile(
        rf'oraos_{VERSION}_(amd64|arm64)\.deb|SHA256SUMS(\.sig)?|install\.sh'
        rf'|oraos-{VERSION}-(amd64\.iso|raspberrypi-arm64\.img\.xz)(\.sha256(\.sig)?)?'
        rf'|oraos-{VERSION}-amd64\.build(-[0-9A-Za-z]{{6}})?\.log'),
}


# --- Anzeige -----------------------------------------------------------------------
def human(size):
    for unit in ('B', 'KiB', 'MiB', 'GiB'):
        if size < 1024 or unit == 'GiB':
            return f'{size} B' if unit == 'B' else f'{size:.1f} {unit}'.replace('.', ',')
        size /= 1024


def show(path):
    """Projektpfade kurz, Sonderzeichen sichtbar und für die Shell passend."""
    path = path.removeprefix(ROOT + '/')
    if re.fullmatch(r'[\w./+~:@%,=-]+', path):
        return path
    return shlex.quote(path) if path.isprintable() else ascii(path)


def user(uid):
    try:
        return pwd.getpwuid(uid).pw_name
    except KeyError:
        return f'UID {uid}'


def inside(path, parent):
    return path == parent or path.startswith(parent.rstrip('/') + '/')


def own_uids():
    uids = {os.geteuid()}
    if os.geteuid() == 0:
        uids.add(os.stat(ROOT).st_uid)
    return uids


# --- Zustand des Systems -------------------------------------------------------------
def mounts():
    """Alle Einhängepunkte. Der Kernel kodiert Sonderzeichen oktal."""
    with open('/proc/self/mountinfo', 'rb') as table:
        return [os.fsdecode(re.sub(rb'\\([0-7]{3})', lambda m: bytes([int(m[1], 8)]), row.split()[4]))
                for row in table]


def file_locks():
    """(major, minor, inode) → PID aller Dateisperren, auch anderer Benutzer."""
    found = {}
    with open('/proc/locks', encoding='ascii') as table:
        for row in table:
            match = re.search(r' (-?\d+) ([0-9a-f]+):([0-9a-f]+):(\d+) ', row)
            if match and int(match[1]) != os.getpid():
                found[int(match[2], 16), int(match[3], 16), int(match[4])] = match[1]
    return found


def lock_key(st):
    return os.major(st.st_dev), os.minor(st.st_dev), st.st_ino


def open_paths():
    """Pfad → Nutzer aller offenen Dateien, soweit für diesen Benutzer lesbar."""
    found = {}
    for pid in filter(str.isdigit, os.listdir('/proc')):
        if int(pid) == os.getpid():
            continue
        base, paths = f'/proc/{pid}', []
        links = ['cwd', 'root', 'exe']
        with contextlib.suppress(OSError):
            links += [f'fd/{fd}' for fd in os.listdir(f'{base}/fd')]
        for link in links:
            with contextlib.suppress(OSError):
                paths.append(os.readlink(f'{base}/{link}'))
        with contextlib.suppress(OSError), open(f'{base}/maps', 'rb') as table:
            paths += {os.fsdecode(row.split(None, 5)[5].rstrip(b'\n')) for row in table if b'/' in row}
        name = '?'
        with contextlib.suppress(OSError), open(f'{base}/comm', errors='replace') as comm:
            name = comm.read().strip()
        for path in paths:
            if path.startswith('/'):
                found.setdefault(path, f'{name}, PID {pid}')
    for device in os.listdir('/sys/block') if os.path.isdir('/sys/block') else ():
        with contextlib.suppress(OSError), open(f'/sys/block/{device}/loop/backing_file', 'rb') as backing:
            found.setdefault(os.fsdecode(backing.read().rstrip(b'\n')), device)
    return found


def test_dirs():
    return {name: os.path.realpath(os.environ[name])
            for name in ('ORAOS_VM_DIR', 'ORAOS_ITEST_DIR') if os.environ.get(name)}


# --- Ausgabeordner -------------------------------------------------------------------
class Area:
    """BUILD_DIR oder DIST_DIR. problem nennt, warum er unangetastet bleibt."""

    def __init__(self, kind, value):
        self.kind, self.value = kind, value
        self.path = os.path.normpath(os.path.join(ROOT, value or '.'))
        self.exists = os.path.lexists(self.path)
        self.problem = self._check()

    def _check(self):
        rel = os.path.relpath(self.path, ROOT)
        parts = rel.split('/')
        if not self.value or rel == '.' or parts[0] == '..':
            return 'liegt nicht als eigener Ordner im Projekt'
        if '.git' in parts or 'dev-data' in parts:
            return 'gehört zu Git oder den Entwicklungsdaten'
        if not self.exists:
            return ''
        if os.path.realpath(self.path) != self.path:
            return f'ist ein Link nach {show(os.path.realpath(self.path))}'
        st = os.lstat(self.path)
        if not stat.S_ISDIR(st.st_mode):
            return 'ist kein Ordner'
        if st.st_uid not in own_uids():
            return f'gehört {user(st.st_uid)}'
        if self.path in mounts():
            return 'ist eingehängt'
        if testvm_above(self.path) or any(inside(self.path, path) for path in test_dirs().values()):
            return 'gehört zu einem Testsystem'
        env = {key: value for key, value in os.environ.items() if not key.startswith('GIT_')}
        try:
            tracked = subprocess.run(
                ['git', '--literal-pathspecs', '-C', ROOT, 'ls-files', '--', rel],
                env=env, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, timeout=60, check=True).stdout
        except (OSError, subprocess.SubprocessError):
            # Ohne Git ist nur bei den Standardnamen klar, was darin liegt.
            return '' if rel in ('build', 'dist') else 'lässt sich ohne Git nicht prüfen'
        return 'enthält versionierte Dateien' if tracked else ''

    def known(self, path):
        return bool(KNOWN[self.kind].fullmatch(os.path.relpath(path, self.path)))

    def entries(self):
        if self.problem or not self.exists:
            return []
        return [os.path.join(self.path, name) for name in os.listdir(self.path)]


def testvm_above(path):
    """Ordner einer Test-VM, in dem path liegt (nur innerhalb des Projekts)."""
    while inside(path, ROOT) and path != ROOT:
        if os.path.lexists(os.path.join(path, TESTVM)):
            return path
        path = os.path.dirname(path)
    return ''


def areas():
    return [Area('BUILD_DIR', os.environ.get('BUILD_DIR', 'build')),
            Area('DIST_DIR', os.environ.get('DIST_DIR', 'dist'))]


# --- Prüfen ----------------------------------------------------------------------------
class Item:
    def __init__(self, path):
        self.path, self.st = path, os.lstat(path)
        self.size, self.newest = 0, 0
        self.blocked, self.notes, self.links, self.hard = [], [], [], {}
        self.fd = None  # Sperre eines Restes

    def block(self, reason):
        if reason not in self.blocked:
            self.blocked.append(reason)

    def note(self, text):
        if text not in self.notes:
            self.notes.append(text)

    @property
    def date(self):
        return time.strftime('%Y-%m-%d', time.localtime(self.newest or self.st.st_mtime))

    def line(self, *extra):
        text = '; '.join([*extra, *self.notes])
        return f'  {human(self.size):>10}  {self.date}  {show(self.path)}' + (f'  [{text}]' if text else '')


def scan(path, owners, locks=()):
    """Liest path vollständig ein, ohne Links zu folgen. owners=None: alle erlaubt."""
    item = Item(path)
    pending = [(path, item.st)]
    while pending:
        current, st = pending.pop()
        name, mode = os.path.basename(current), st.st_mode
        if stat.S_ISLNK(mode):
            with contextlib.suppress(OSError):
                item.links.append((current, os.readlink(current)))
        elif name == 'dev-data':
            item.block(f'geschützt: Entwicklungsdaten {show(current)} (dev-data)')
        elif name == TESTVM:
            item.block(f'geschützt: Testsystem {show(os.path.dirname(current))}, dafür make vm-destroy verwenden')
        elif name == '.git':
            item.note('Git-Arbeitsordner')
        elif stat.S_ISREG(mode) and name.endswith(IMAGES) and current != path:
            item.note('enthält Abbilder')
        if owners is not None and st.st_uid not in owners:
            item.block(f'enthält Dateien von {user(st.st_uid)}' + (', mit sudo prüfen' if st.st_uid == 0 else ''))
        if lock_key(st) in locks:
            item.block(f'in Benutzung: {show(current)} (Sperre)')
        if st.st_dev != item.st.st_dev:
            item.block(f'eingehängt: {show(current)}')
            continue
        blocks = st.st_blocks * 512
        if stat.S_ISDIR(mode):
            item.size += blocks
            try:
                with os.scandir(current) as entries:
                    for entry in entries:
                        with contextlib.suppress(FileNotFoundError):
                            pending.append((entry.path, entry.stat(follow_symlinks=False)))
            except FileNotFoundError:
                pass
            except OSError as error:
                item.block(f'nicht lesbar: {show(current)} ({error.strerror})')
            continue
        if stat.S_ISREG(mode):
            item.newest = max(item.newest, st.st_mtime)
        if st.st_nlink > 1:
            seen = item.hard.setdefault((st.st_dev, st.st_ino), [blocks, st.st_nlink, 0])
            seen[2] += 1
            if seen[2] > 1:
                continue
        item.size += blocks
    kept = freed([item])
    if human(kept) != human(item.size):
        item.note(f'Hardlinks außerhalb, frei werden {human(kept)}')
    return item


def freed(items):
    """Tatsächlich frei werdender Platz: Hardlinks zählen erst mit dem letzten Namen."""
    total, hard = 0, {}
    for item in items:
        total += item.size - sum(blocks for blocks, _, _ in item.hard.values())
        for key, (blocks, links, seen) in item.hard.items():
            hard.setdefault(key, [blocks, links, 0])[2] += seen
    return total + sum(blocks for blocks, links, seen in hard.values() if seen >= links)


def check_use(item, used, mounted):
    for path, who in used.items():
        if inside(path, item.path):
            item.block(f'in Benutzung: {show(path)} ({who})')
            break
    for path in mounted:
        if inside(path, item.path):
            item.block(f'eingehängt: {show(path)} (siehe findmnt)')


def check_area_item(item, area, *, leftover=False):
    """Zusätzliche Regeln für frei gewählte Einträge in BUILD_DIR und DIST_DIR."""
    path = item.path
    if 'dev-data' in os.path.relpath(path, area.path).split('/')[:-1]:
        item.block('geschützt: Entwicklungsdaten (dev-data)')
    vm = testvm_above(os.path.dirname(path))
    if vm:
        item.block(f'geschützt: Testsystem {show(vm)}, dafür make vm-destroy verwenden')
    for name, test in test_dirs().items():
        if inside(test, path) or inside(path, test):
            item.block(f'geschützt: Testsystem aus {name}')
    now = time.time()
    if not leftover and now - RECENT < item.newest <= now + 60 and not area.known(path):
        item.block(f'gerade erst geändert, vielleicht läuft noch ein Build (Wartezeit {RECENT // 60} Minuten)')


def link_targets(items, bases):
    """(Link, Ziel) aller Links, die in einen der Ausgabeordner führen."""
    found = []
    for item in items:
        for link, target in item.links:
            lexical = os.path.normpath(os.path.join(os.path.dirname(link), target))
            if any(inside(lexical, base) for base in bases):
                found += [(link, path) for path in {lexical, os.path.realpath(link)}
                          if any(path != base and inside(path, base) for base in bases)]
    return found


def check_links(item, targets, selected):
    links = sorted({link for link, target in targets
                    if (inside(target, item.path) or inside(item.path, target))
                    and not any(inside(link, path) for path in selected)})
    if links:
        more = f' und {len(links) - 3} weiteren' if len(links) > 3 else ''
        item.block(f'verlinkt von {", ".join(map(show, links[:3]))}{more}, gemeinsam auswählen')


# --- Reste abgebrochener Builds --------------------------------------------------------
def open_parent(path):
    """Öffnet den Elternordner Schritt für Schritt, ohne einem Link zu folgen."""
    flags = os.O_PATH | os.O_DIRECTORY | os.O_NOFOLLOW | os.O_CLOEXEC
    fd = os.open('/', flags)
    for part in filter(None, os.path.dirname(path).split('/')):
        try:
            step = os.open(part, flags, dir_fd=fd)
        finally:
            os.close(fd)
        fd = step
    return fd


def claim(path, locks):
    """→ (Deskriptor mit Sperre, '') bei einem sicheren Rest, sonst (None, Grund)."""
    if 'dev-data' in path.split('/'):
        return None, 'geschützt: Entwicklungsdaten (dev-data)'
    parent = open_parent(path)
    name, fd = os.path.basename(path), None
    try:
        st = os.stat(name, dir_fd=parent, follow_symlinks=False)
        if stat.S_ISLNK(st.st_mode) or not stat.S_ISDIR(st.st_mode):
            return None, 'unklar: ist ein Link oder kein Ordner'
        if lock_key(st) in locks:
            return None, 'läuft noch'
        if st.st_uid != os.geteuid():
            return None, f'unklar: gehört {user(st.st_uid)}' + (', mit sudo prüfen' if st.st_uid == 0 else '')
        fd = os.open(name, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW | os.O_CLOEXEC, dir_fd=parent)
        try:
            with open(os.open(MARKER, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK, dir_fd=fd), 'rb') as marker:
                info = os.fstat(marker.fileno())
                valid = stat.S_ISREG(info.st_mode) and info.st_uid == st.st_uid and \
                    marker.read(256) == f'{name} {os.fstat(fd).st_ino}\n'.encode()
        except OSError:
            valid = False
        if not valid:
            return None, 'unklar: ohne gültige Kennung'
        try:
            fcntl.flock(fd, fcntl.LOCK_EX | fcntl.LOCK_NB)
        except BlockingIOError:
            return None, 'läuft noch'
        held, fd = fd, None
        return held, ''
    except OSError as error:
        return None, f'unklar: {error.strerror}'
    finally:
        os.close(parent)
        if fd is not None:
            os.close(fd)


def leftover_paths(dirs):
    found = {}
    for base in dirs:
        base = os.path.realpath(base)
        with contextlib.suppress(OSError):
            for name in os.listdir(base):
                if LEFTOVER.fullmatch(name):
                    found[os.path.join(base, name)] = None
    return sorted(found)


def leftover_items(dirs, locks, used=None, mounted=()):
    """→ (sichere Reste, [(Pfad, Grund)] für laufende und unklare Ordner)."""
    items, others = [], []
    for path in leftover_paths(dirs):
        fd, reason = claim(path, locks)
        if fd is None:
            if os.path.lexists(path):  # sonst eben regulär beendet
                others.append((path, reason))
            continue
        try:
            item = scan(path, None, locks)
            check_use(item, open_paths() if used is None else used, mounted or mounts())
            items.append(item)
        except OSError as error:
            others.append((path, f'unklar: {error.strerror}'))
        finally:
            os.close(fd)
    return items, others


def default_dirs(found_areas):
    return [os.environ.get('TMPDIR') or '/tmp', '/tmp', '/var/tmp'] + \
        [area.path for area in found_areas if area.exists and not area.problem]


# --- Löschen ---------------------------------------------------------------------------
def remove(parent, name, expected):
    """Löscht name in parent. Links werden entfernt, nie verfolgt. Kennung zuletzt."""
    st = os.stat(name, dir_fd=parent, follow_symlinks=False)
    if st.st_dev != expected.st_dev:
        raise OSError(errno.EXDEV, 'anderes Dateisystem', name)
    if not stat.S_ISDIR(st.st_mode):
        os.unlink(name, dir_fd=parent)
        return
    fd = os.open(name, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW | os.O_CLOEXEC, dir_fd=parent)
    try:
        if not os.path.samestat(os.fstat(fd), st):
            raise OSError(errno.ESTALE, 'wurde ausgetauscht', name)
        if st.st_mode & 0o300 != 0o300 and st.st_uid == os.geteuid():
            os.fchmod(fd, 0o700)  # z. B. schreibgeschützter Go-Modulcache
        for child in sorted(os.listdir(fd), key=lambda child: child == MARKER):
            remove(fd, child, expected)
    finally:
        os.close(fd)
    os.rmdir(name, dir_fd=parent)


def delete(item):
    """Löscht einen geprüften Eintrag, wenn er seitdem derselbe geblieben ist."""
    parent = open_parent(item.path)
    try:
        name = os.path.basename(item.path)
        if not os.path.samestat(os.stat(name, dir_fd=parent, follow_symlinks=False), item.st):
            raise OSError(errno.ESTALE, 'wurde ausgetauscht', name)
        if any(inside(path, item.path) for path in mounts()):
            raise OSError(errno.EBUSY, 'inzwischen eingehängt', name)
        remove(parent, name, item.st)
    finally:
        os.close(parent)


# --- Befehle ---------------------------------------------------------------------------
def command(path):
    """Passender Aufruf zum Bereinigen eines Restes."""
    if os.geteuid() != 0 and os.path.realpath(os.getcwd()) == ROOT and re.fullmatch(r'[\w./+~-]+', path):
        return f'make clean-select ITEMS={path}', 'YES=1'
    prefix = 'sudo ' if os.geteuid() == 0 else ''
    return f'{prefix}python3 -I {shlex.quote(SCRIPT)} select {shlex.quote(path)}', '--yes'


def locate(value, found_areas):
    """→ (Pfad, Ausgabeordner oder None, Grund). Ohne Ausgabeordner: möglicher Rest."""
    names = ' oder '.join(area.value or area.kind for area in found_areas)
    outside = f'liegt nicht eindeutig in {names} und ist kein Rest eines Builds'
    path = os.path.normpath(os.path.join(ROOT, value))
    if not value or '..' in value.split('/') or path == '/':
        return path, None, outside
    real = os.path.join(os.path.realpath(os.path.dirname(path)), os.path.basename(path))
    # Der innerste Ausgabeordner zählt, falls einer im anderen liegt.
    for area in sorted(found_areas, key=lambda area: -len(area.path)):
        if path != area.path and inside(path, area.path):
            if area.problem:
                return path, None, f'{area.value} {area.problem}'
            if real != path:
                return path, None, f'führt über einen Link nach {show(real)}'
            return path, area, '' if os.path.lexists(path) else 'nicht gefunden'
    if LEFTOVER.fullmatch(os.path.basename(real)):
        return real, None, '' if os.path.lexists(real) else 'nicht gefunden'
    return path, None, outside


def run_list(values, dirs):
    found, status = areas(), 0
    owners, locks, used, mounted = own_uids(), file_locks(), open_paths(), mounts()
    groups = {}
    for area in found:
        if area.problem:
            print(f'{area.kind} {show(area.value)} {area.problem} und bleibt unangetastet.')
        elif area.path not in groups:
            groups[area.path] = [scan(path, owners, locks) for path in area.entries()]
    everything = [item for items in groups.values() for item in items]
    targets = link_targets(everything, list(groups))
    if values:
        groups = {}
        for value in values:
            path, area, reason = locate(value, found)
            if not area or reason or not stat.S_ISDIR(os.lstat(path).st_mode):
                print(f'{show(value)}: {reason or "kein Ordner in den Ausgabeordnern"}', file=sys.stderr)
                status = 1
                continue
            groups[path] = [scan(os.path.join(path, name), owners, locks) for name in os.listdir(path)]
    leftovers, others = leftover_items(dirs or default_dirs(found), locks, used, mounted)
    special = {item.path for item in leftovers} | {path for path, _ in others}
    for base, items in groups.items():
        print(f'{show(base)}: {len(items)} Einträge, {human(sum(item.size for item in items))}')
        area = locate(os.path.join(base, 'x'), found)[1]
        for item in sorted(items, key=lambda item: (-item.size, item.path)):
            if item.path in special:
                continue
            check_use(item, used, mounted)
            check_area_item(item, area)
            check_links(item, targets, [item.path])
            state = 'Ergebnis, löscht auch make clean' if area.known(item.path) else ''
            print(item.line(*filter(None, [state]), *item.blocked))
    if not values:
        print('Reste abgebrochener Builds:' + ('' if leftovers or others else ' keine'))
        for item in leftovers:
            print(item.line(*item.blocked))
        for path, reason in others:
            print(f'  {"":>10}  {"":10}  {show(path)}  [{reason}]')
    print('Auswählen: make clean-select ITEMS="PFAD …" (Vorschau, löscht erst mit YES=1)')
    return status


def run_select(values, yes):
    if not values:
        print('Auswahl fehlt: make clean-select ITEMS="build/… dist/…" (Pfade zeigt make clean-list)', file=sys.stderr)
        return 2
    found, refused, chosen = areas(), [], {}
    for value in values:
        path, area, reason = locate(value, found)
        if reason:
            refused.append(f'{show(value)}: {reason}')
        else:
            chosen[path] = area
    # Ein mitgewählter Elternordner schließt seinen Inhalt ein.
    chosen = {path: area for path, area in chosen.items()
              if not any(path != other and inside(path, other) for other in chosen)}
    owners, locks, used, mounted = own_uids(), file_locks(), open_paths(), mounts()
    items = []
    for path, area in chosen.items():
        fd, reason = claim(path, locks) if LEFTOVER.fullmatch(os.path.basename(path)) else (None, '')
        if fd is None and (area is None or reason):
            refused.append(f'{show(path)}: {reason}')
            continue
        item = scan(path, owners if fd is None else None, locks)
        item.fd = fd  # Die Sperre hält bis zum Ende dieses Programms.
        check_use(item, used, mounted)
        if area is not None:
            check_area_item(item, area, leftover=fd is not None)
        items.append(item)
    bases = list({area.path for area in found if area.exists and not area.problem})
    if any(chosen.values()):
        everything = [scan(path, None) for base in bases for path in Area.entries(
            next(area for area in found if area.path == base))]
        targets = link_targets(everything, bases)
        for item in items:
            check_links(item, targets, chosen)
    for item in items:
        print(item.line())
        refused += [f'{show(item.path)}: {reason}' for reason in item.blocked]
    if refused:
        print('Nichts gelöscht:', file=sys.stderr)
        for reason in refused:
            print(f'  {reason}', file=sys.stderr)
        return 1
    if not yes:
        print(f'Vorschau: {human(freed(items))} würden frei. Löschen mit YES=1 (make) oder --yes.')
        return 0
    total, status = freed(items), 0
    for item in items:
        try:
            delete(item)
            print(f'Gelöscht: {show(item.path)}')
        except (OSError, RecursionError) as error:
            print(f'Unvollständig gelöscht: {show(item.path)}: {error}', file=sys.stderr)
            status = 1
    if not status:
        print(f'{human(total)} freigegeben.')
    return status


def run_clean():
    found, status, count, total = areas(), 0, 0, 0
    used, mounted, owners = open_paths(), mounts(), own_uids() | {0}  # make iso schreibt als root
    for area in found:
        if area.problem:
            print(f'{area.kind} {show(area.value)} {area.problem} und bleibt unangetastet.', file=sys.stderr)
            status = 1
            continue
        candidates = area.entries()
        if area.kind == 'BUILD_DIR':
            candidates.append(os.path.join(area.path, 'arm64', 'orad'))
        for path in filter(area.known, candidates):
            # Nur echte Dateien: Links, Ordner und Ordner hinter Links bleiben.
            if os.path.realpath(path) != path or not os.path.isfile(path):
                continue
            item = Item(path)
            check_use(item, used, mounted)
            if item.st.st_uid not in owners:
                item.block(f'gehört {user(item.st.st_uid)}')
            try:
                if not item.blocked:
                    delete(item)
                    count += 1
                    total += item.st.st_blocks * 512 if item.st.st_nlink == 1 else 0
            except OSError as error:
                item.block(error.strerror)
            for reason in item.blocked:
                print(f'Bleibt: {show(path)}: {reason}', file=sys.stderr)
                status = 1
        # rmdir entfernt nur leere Ordner und keine Links.
        for path in [os.path.join(area.path, 'arm64')] * (area.kind == 'BUILD_DIR') + [area.path]:
            with contextlib.suppress(OSError):
                os.rmdir(path)
    print(f'{count} Build-Ergebnisse gelöscht, {human(total)} freigegeben.')
    for area in found:
        names = [] if area.problem or not os.path.isdir(area.path) else os.listdir(area.path)
        if names:
            print(f'{show(area.path)}: {len(names)} andere Einträge bleiben, siehe make clean-list')
    return status


def run_hint(dirs):
    leftovers, others = leftover_items(dirs, file_locks())
    if leftovers:
        print('Hinweis: Reste abgebrochener Builds gefunden, nichts gelöscht. '
              f'Vorschau (zum Löschen {command(leftovers[0].path)[1]} anhängen):', file=sys.stderr)
    for item in leftovers:
        what = f'{show(item.path)} [{item.blocked[0]}]' if item.blocked else command(item.path)[0]
        print(f'  {human(item.size)} vom {item.date}:  {what}', file=sys.stderr)
    unclear = sum(reason.startswith('unklar') for _, reason in others)
    if unclear:
        print(f'Hinweis: {unclear} ähnlich benannte Ordner sind unklar, siehe make clean-list', file=sys.stderr)


def main(argv):
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    commands = parser.add_subparsers(dest='command', required=True, metavar='BEFEHL')
    sub = commands.add_parser('list', help='Einträge, Reste und Speicherbedarf anzeigen')
    sub.add_argument('paths', nargs='*', metavar='ORDNER', help='nur den Inhalt dieser Ordner zeigen')
    sub.add_argument('--dir', action='append', help='Reste nur in diesem Ordner suchen (mehrfach möglich)')
    sub = commands.add_parser('select', help='Auswahl prüfen, mit --yes löschen')
    sub.add_argument('paths', nargs='*', metavar='PFAD', help='relativ zum Projekt oder absolut')
    sub.add_argument('--yes', action='store_true', help='wirklich löschen')
    commands.add_parser('clean', help='bekannte Build-Ergebnisse löschen')
    sub = commands.add_parser('hint', help='nur Reste melden (für die Build-Skripte)')
    sub.add_argument('--dir', action='append', required=True)
    args = parser.parse_args(argv)
    if args.command == 'list':
        return run_list(args.paths, args.dir)
    if args.command == 'select':
        return run_select(args.paths, args.yes)
    if args.command == 'clean':
        return run_clean()
    try:
        run_hint(args.dir)
    except Exception as error:  # Ein Hinweis darf keinen Build aufhalten.
        print(f'Hinweis: Reste ließen sich nicht prüfen ({error})', file=sys.stderr)
    return 0


if __name__ == '__main__':
    sys.stdout.reconfigure(errors='backslashreplace')
    sys.stderr.reconfigure(errors='backslashreplace')
    try:
        sys.exit(main(sys.argv[1:]))
    except KeyboardInterrupt:
        sys.exit('Abgebrochen, der Rest der Auswahl bleibt.')
    except OSError as problem:
        sys.exit(f'Abgebrochen: {problem}')
