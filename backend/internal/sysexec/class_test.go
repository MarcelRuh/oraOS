package sysexec

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
)

func must(c Cmd, err error) func(t *testing.T) Cmd {
	return func(t *testing.T) Cmd {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
}

func TestClassOfEveryBuilder(t *testing.T) {
	d := ByID("/dev/disk/by-id/ata-TEST_SERIAL1")
	app := ComposeProject{Name: "oraos-jellyfin", Dir: "/var/lib/oraos/apps/jellyfin"}
	cases := map[string]struct {
		c    Cmd
		err  error
		want Class
	}{}
	add := func(name string, want Class, c Cmd, err error) {
		cases[name] = struct {
			c    Cmd
			err  error
			want Class
		}{c, err, want}
	}
	add("lsblk", ReadOnly, LsblkJSON(), nil)
	add("hostname get", ReadOnly, HostnameGet(), nil)
	add("timezone get", ReadOnly, TimezoneGet(), nil)
	add("timezone list", ReadOnly, TimezoneList(), nil)
	c0, err0 := HostnameSet("keller-nas")
	add("hostname set", Change, c0, err0)
	c0, err0 = TimezoneSet("Europe/Berlin")
	add("timezone set", Change, c0, err0)
	add("zfs list", ReadOnly, ZfsListAll(), nil)
	add("zfs file paths", ReadOnly, ZfsListFiles(), nil)
	add("zfs pool space", ReadOnly, ZfsListPoolSpace(), nil)
	add("zfs snapshot names", ReadOnly, ZfsListSnapshotNames(), nil)
	add("zfs snapshots", ReadOnly, ZfsListSnapshots(), nil)
	c, err := ZpoolScrub("tank")
	add("scrub", Change, c, err)
	c, err = ZpoolScrubStop("tank")
	add("scrub stop", Change, c, err)
	c, err = ZpoolClear("tank")
	add("clear", Change, c, err)
	c, err = ZfsCreate("tank/fotos", 1<<30, "folder")
	add("zfs create", Change, c, err)
	c, err = ZfsSetQuota("tank/fotos", 0)
	add("zfs set", Change, c, err)
	c, err = ZfsSnapshot("tank/fotos@manuell-1")
	add("snapshot", Change, c, err)
	c, err = ZfsDestroyAutoSnapshot("tank/fotos@oraos-auto-daily-20260101-0000")
	add("auto destroy", Change, c, err)
	c, err = ZfsDestroy("tank/fotos")
	add("zfs destroy", Destroy, c, err)
	c, err = ZfsDestroySnapshot("tank/fotos@manuell-1")
	add("snap destroy", Destroy, c, err)
	c, err = ZfsRollback("tank/fotos@manuell-1")
	add("rollback", Destroy, c, err)
	c, err = ZpoolReplace("tank", "1234567890", d)
	add("replace", Destroy, c, err)
	c, err = ZpoolAttach("tank", "raidz1-0", d)
	add("attach", Destroy, c, err)
	c, err = ZpoolAdd("tank", Vdev{Kind: VdevMirror, Disks: []ByID{d, "/dev/disk/by-id/ata-TEST_SERIAL2"}})
	add("add", Destroy, c, err)
	c, err = SmartctlTest(d, "short")
	add("smart test", Change, c, err)
	c, err = UseraddCmd("anna")
	add("useradd", Change, c, err)
	c, err = UserdelCmd("anna")
	add("userdel", Change, c, err)
	c, err = SmbpasswdSet("anna", "geheim-geheim")
	add("smbpasswd set", Change, c, err)
	c, err = SmbpasswdToggle("anna", false)
	add("smbpasswd -d", Change, c, err)
	c, err = SmbpasswdDelete("anna")
	add("smbpasswd -x", Change, c, err)
	add("smb reload", Change, SmbReload(), nil)
	c, err = SmbCloseShare("Time Machine")
	add("smb close", Change, c, err)
	c, err = SystemctlIsActive("smbd", "docker")
	add("is-active", ReadOnly, c, err)
	c, err = SystemctlUnit("restart", "smbd")
	add("restart", Change, c, err)
	c, err = SystemctlUnit("restart", "orad")
	add("orad restart after restore", Change, c, err)
	if !slices.Equal(c.args, []string{"restart", "--no-block", "orad"}) {
		t.Fatalf("orad muss seinen Neustart asynchron anfordern: %v", c.args)
	}
	c, err = SystemctlPower("reboot")
	add("reboot", Change, c, err)
	c, err = HostnameSet("oraos")
	add("hostname", Change, c, err)
	c, err = TimezoneSet("Europe/Berlin")
	add("timezone", Change, c, err)
	add("tz list", ReadOnly, TimezoneList(), nil)
	c, err = ComposePull(app)
	add("pull", Change, c, err)
	c, err = RestorePull(app)
	add("restore pull", Change, c, err)
	c, err = RestoreUp(app)
	add("restore up", Change, c, err)
	c, err = ContainerImage(strings.Repeat("a", 64))
	add("image id", ReadOnly, c, err)
	for _, bad := range []string{"", "--help", "abc", strings.Repeat("z", 64)} {
		if _, err := ContainerImage(bad); err == nil {
			t.Errorf("Container-ID %q angenommen", bad)
		}
	}
	c, err = ComposeUp(app)
	add("up", Change, c, err)
	c, err = ComposeCreate(app, false)
	add("up no-start", Change, c, err)
	c, err = ComposeCreate(app, true)
	add("up no-start pinned", Change, c, err)
	for _, kind := range []string{DockerContainer, DockerImage, DockerVolume, DockerNetwork} {
		c, err = DockerList(kind)
		add("docker list "+kind, ReadOnly, c, err)
		ref := strings.Repeat("a", 64)
		if kind == DockerImage {
			ref = "sha256:" + ref
		}
		c, err = DockerRemove(kind, ref)
		add("docker rm "+kind, Destroy, c, err)
	}
	c, err = ContainerDetails([]string{strings.Repeat("a", 64)})
	add("container details", ReadOnly, c, err)
	c, err = ContainerLogs(strings.Repeat("a", 64), 200)
	add("container logs", ReadOnly, c, err)
	for _, action := range []string{"start", "stop", "restart"} {
		c, err = ContainerAction(strings.Repeat("a", 64), action)
		add("container "+action, Change, c, err)
	}
	c, err = ComposeDown(app)
	add("down", Change, c, err)
	c, err = ComposeAction(app, "restart")
	add("compose restart", Change, c, err)
	c, err = ComposePs(app)
	add("ps", ReadOnly, c, err)
	c, err = ComposeLogs(app, 100)
	add("logs", ReadOnly, c, err)
	add("docker version", ReadOnly, DockerVersion(), nil)
	add("container list", ReadOnly, ContainerList(), nil)
	c, err = ContainerStats([]string{strings.Repeat("a1", 32), strings.Repeat("b2", 32)})
	add("container stats", ReadOnly, c, err)
	c, err = ImageInspect("ghcr.io/immich-app/immich-server:release")
	add("image inspect", ReadOnly, c, err)
	add("image prune", Change, ImagePrune(), nil)
	c, err = WipefsAll(d)
	add("wipefs", Destroy, c, err)

	// Installer
	p2 := mustPart(t, d, 2)
	p3 := mustPart(t, d, 3)
	c, err = SgdiskZap(d)
	add("sgdisk zap", Destroy, c, err)
	c, err = SgdiskLayout(d)
	add("sgdisk layout", Destroy, c, err)
	c, err = MkfsFatESP(p2, "0A1B2C3D")
	add("mkfs.fat", Destroy, c, err)
	c, err = Mke2fsRoot(p3, "0b7c3a52-2f43-4c3e-9d1b-3c1f2a6b7d8e")
	add("mke2fs", Destroy, c, err)
	c, err = MountTargetRoot(p3)
	add("mount root", Change, c, err)
	c, err = MountTargetESP(p2)
	add("mount esp", Change, c, err)
	for _, dir := range []string{"/dev", "/proc", "/sys"} {
		c, err = MountTargetBind(dir)
		add("mount bind "+dir, Change, c, err)
		c, err = MountTargetSlave(dir)
		add("mount slave "+dir, Change, c, err)
	}
	add("umount", Change, UmountTarget(false), nil)
	add("umount lazy", Change, UmountTarget(true), nil)
	add("unsquashfs", Destroy, UnsquashfsTarget(), nil)
	c, err = AptPurge("live-boot", "cage")
	add("apt purge", Destroy, c, err)
	c, err = AptAutoremove()
	add("apt autoremove", Destroy, c, err)
	c, err = UpdateInitramfs("6.12.48+deb13-amd64", true)
	add("initramfs", Destroy, c, err)
	c, err = DkmsAutoinstall("6.12.48+deb13-amd64")
	add("dkms", Destroy, c, err)
	c, err = LocaleGen()
	add("locale-gen", Destroy, c, err)
	c, err = SSHKeygenHost()
	add("ssh-keygen", Destroy, c, err)
	c, err = GrubInstallBIOS(d)
	add("grub bios", Destroy, c, err)
	c, err = GrubInstallEFI()
	add("grub efi", Destroy, c, err)
	c, err = UpdateGrub()
	add("update-grub", Destroy, c, err)
	c, err = ChrootUseradd("marcel", "/usr/bin/oraos-test-login")
	add("chroot useradd", Destroy, c, err)
	c, err = ChrootChpasswd("marcel", "geheim-geheim")
	add("chroot chpasswd", Destroy, c, err)
	c, err = ChrootUserdelKiosk()
	add("chroot userdel", Destroy, c, err)

	for name, tc := range cases {
		if tc.err != nil {
			t.Errorf("%s: %v", name, tc.err)
			continue
		}
		if got := tc.c.Class(); got != tc.want {
			t.Errorf("%s (%s): Klasse %s, erwartet %s", name, tc.c, got, tc.want)
		}
	}
}

func statsArgs(ids ...string) []string {
	return append([]string{"stats", "--no-stream", "--no-trunc", "--format", ContainerStatsFormat}, ids...)
}

func TestContainerStatsIDs(t *testing.T) {
	id := strings.Repeat("0f", 32)
	if c, err := ContainerStats(slices.Repeat([]string{id}, MaxStatsContainers)); err != nil || c.Class() != ReadOnly {
		t.Errorf("höchste Anzahl abgelehnt: %v", err)
	}
	for name, ids := range map[string][]string{
		"keine":          nil,
		"zu viele":       slices.Repeat([]string{id}, MaxStatsContainers+1),
		"Name":           {"oraos-a-app-1"},
		"Schalter":       {id, "--all"},
		"gekürzt":        {id[:12]},
		"Großbuchstaben": {strings.ToUpper(id)},
		"Zeilenumbruch":  {id + "\n"},
		"leer":           {id, ""},
	} {
		if _, err := ContainerStats(ids); err == nil {
			t.Errorf("%s: angenommen", name)
		}
	}
}

func TestClassifyFailsClosed(t *testing.T) {
	cases := []struct {
		p    Program
		args []string
	}{
		{Zfs, []string{"destroy", "-r", "tank/x@oraos-auto-daily-1"}},
		{Zfs, []string{"destroy", "tank/x"}},
		{Zfs, []string{"destroy", "tank/x@manuell"}},
		{Zfs, []string{"rollback", "tank/x@a"}},
		{Zfs, []string{"promote", "tank/x"}},
		{Zpool, []string{"offline", "tank", "123"}},
		{Zpool, []string{"labelclear", "-f", "x"}},
		{Zpool, []string{"import", "-f", "tank"}},
		{Smartctl, []string{"-t", "short", "--captive", "/dev/disk/by-id/ata-x"}},
		{Smartctl, []string{"--smart=off", "/dev/disk/by-id/ata-x"}},
		{Useradd, []string{"-o", "-u", "0", "-M", "-s", NologinShell, "x"}},
		{Useradd, []string{"-s", "/usr/bin/python3", "x"}},
		{Userdel, []string{"-r", "x"}},
		{Smbpasswd, []string{"-a", "x"}},
		{Systemctl, []string{"mask", "smbd"}},
		{Systemctl, []string{"edit", "smbd"}},
		{Docker, []string{"run", "--privileged", "x"}},
		{Docker, []string{"compose", "--project-name", "oraos-a", "down", "-v"}},
		{Docker, []string{"compose", "--project-name", "oraos-a", "down", "--volumes"}},
		{Docker, []string{"compose", "--project-name", "oraos-a", "down", "--rmi=all"}},
		{Docker, []string{"compose", "--project-name", "oraos-a", "exec", "app", "env"}},
		{Docker, []string{"compose", "--project-name", "oraos-a", "rm", "-f"}},
		{Docker, []string{"compose", "--project-name"}},
		{Docker, []string{"system", "prune", "-af"}},
		{Docker, []string{"image", "prune", "-af"}},
		{Docker, []string{"image", "prune", "--force", "--all"}},
		{Docker, []string{"image", "rm", "x"}},
		{Docker, []string{"image", "inspect", "--format", "{{.Id}}", "x"}},
		{Docker, []string{"image", "inspect", "--format", "{{json .}}", "-f"}},
		{Docker, []string{"volume", "rm", "x"}},
		{Docker, []string{"ps"}},
		{Docker, []string{"ps", "--all", "--no-trunc", "--filter", "label=com.docker.compose.project", "--format", "{{json .}}"}},
		{Docker, append(ContainerList().Args(), "--size")},
		{Docker, []string{"stats"}},
		{Docker, statsArgs()},
		{Docker, statsArgs("oraos-a-app-1")},
		{Docker, statsArgs("--all")},
		{Docker, statsArgs(strings.Repeat("a", 12))},
		{Docker, statsArgs(strings.Repeat("a", 64), "--all")},
		{Docker, statsArgs(slices.Repeat([]string{strings.Repeat("a", 64)}, MaxStatsContainers+1)...)},
		{Docker, []string{"stats", "--no-stream", "--no-trunc", "--format", "{{json .}}", strings.Repeat("a", 64)}},
		{Docker, []string{"stats", "--no-trunc", "--format", ContainerStatsFormat, strings.Repeat("a", 64)}},
		{Udevadm, []string{"trigger"}},
		{Program("perl"), []string{"-e", "1"}},
		{Hostnamectl, []string{"hostname", "neu"}},
		{Hostnamectl, []string{"set-icon-name", "x"}},
		{Timedatectl, []string{"set-time", "2020-01-01"}},
		{Systemctl, []string{"start", "getty@tty1"}},
		{Systemctl, []string{"restart", "--no-block", "smbd"}},
		{Systemctl, []string{"stop", "--no-block", "orad"}},
		{Systemctl, []string{"restart", "--no-block", "smbd", "orad"}},
		{Mount, []string{"-t", "ext4", "/dev/disk/by-id/ata-x-part3", "/"}},
		{Mount, []string{"-t", "ext4", "/dev/disk/by-id/ata-x-part3", TargetRoot + "/../etc"}},
		{Mount, []string{"-o", "remount,rw", "/"}},
		{Mount, []string{"--bind", "/", TargetRoot}},
		{Mount, []string{"--rbind", "/run", TargetRoot + "/run"}},
		{Mount, []string{"--rbind", "/dev", TargetRoot + "/proc"}},
		{Mount, []string{"--make-rshared", TargetRoot + "/dev"}},
		{Mount, []string{"-t", "vfat", "-o", "umask=0000", "/dev/disk/by-id/ata-x-part2", TargetRoot + "/boot/efi"}},
		{Umount, []string{"-R", "/"}},
		{Umount, []string{"-a"}},
		{Umount, []string{"-R", "-l", "/run/live/medium"}},
	}
	for _, tc := range cases {
		if got := classify(tc.p, tc.args); got != Destroy {
			t.Errorf("%s %v: Klasse %s, erwartet destroy", tc.p, tc.args, got)
		}
	}
}

func TestAuthorizeByClass(t *testing.T) {
	ok := func(context.Context, Cmd) error { return nil }
	change := must(ZfsCreate("tank/fotos", 0, "folder"))(t)
	destroy := must(ZfsDestroy("tank/fotos"))(t)
	read := ZfsListAll()

	if err := Authorize(context.Background(), read); err != nil {
		t.Fatalf("lesend ohne Freigabe: %v", err)
	}
	if err := Authorize(context.Background(), change); !errors.Is(err, ErrNoPermit) {
		t.Fatalf("ändernd ohne Freigabe: %v", err)
	}
	opCtx := WithOp(context.Background(), "dataset.create", ok)
	if err := Authorize(opCtx, change); err != nil {
		t.Fatalf("ändernd mit Op-Freigabe: %v", err)
	}
	if err := Authorize(opCtx, destroy); !errors.Is(err, ErrNoPermit) {
		t.Fatalf("zerstörend mit Op-Freigabe muss scheitern: %v", err)
	}
	if err := Authorize(WithOp(context.Background(), "x", nil), change); !errors.Is(err, ErrNoPermit) {
		t.Fatalf("Op-Freigabe ohne Check muss scheitern: %v", err)
	}
	planCtx := WithPermit(context.Background(), Permit{PlanID: "p1", Check: ok})
	if err := Authorize(planCtx, destroy); err != nil {
		t.Fatalf("zerstörend mit Plan: %v", err)
	}
	if err := Authorize(planCtx, change); err != nil {
		t.Fatalf("ändernd mit Plan: %v", err)
	}
}

func TestStdinNeverVisible(t *testing.T) {
	c := must(SmbpasswdSet("anna", "sehr-geheim-123"))(t)
	if !c.HasStdin() {
		t.Fatal("Passwort fehlt in stdin")
	}
	b, err := c.MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{c.String(), string(b), c.GoString()} {
		if strings.Contains(s, "sehr-geheim") {
			t.Fatalf("Passwort sichtbar: %s", s)
		}
	}
	if _, err := SmbpasswdSet("anna", "a\nb"); err == nil {
		t.Fatal("Zeilenumbruch im Passwort angenommen")
	}
}

func TestValueParsers(t *testing.T) {
	for _, s := range []string{"tank/a", "tank/a/b", "tank"} {
		if _, err := ParseDatasetName(s); err != nil {
			t.Errorf("%q abgelehnt: %v", s, err)
		}
	}
	for _, s := range []string{"tank/", "tank//a", "tank/-a", "tank/a b", "/tank", "tank/..", "Tank/a"} {
		if _, err := ParseDatasetName(s); err == nil {
			t.Errorf("%q angenommen", s)
		}
	}
	for _, s := range []string{"123", "mirror-0", "raidz1-2", "raidz-0"} {
		if _, err := ParseVdevRef(s); err != nil {
			t.Errorf("VdevRef %q abgelehnt", s)
		}
	}
	for _, s := range []string{"/dev/sda", "sda", "-f", "mirror", ""} {
		if _, err := ParseVdevRef(s); err == nil {
			t.Errorf("VdevRef %q angenommen", s)
		}
	}
	if _, err := ParseComposeProject("oraos-x", "/var/lib/oraos/apps/x"); err != nil {
		t.Error(err)
	}
	for _, tc := range [][2]string{
		{"x", "/var/lib/oraos/apps/x"},
		{"oraos-x", "/var/lib/oraos/apps/y"},
		{"oraos-x", "var/lib/oraos/apps/x"},
		{"oraos-x", "/var/lib/oraos/../apps/x"},
		{"oraos-X", "/var/lib/oraos/apps/X"},
	} {
		if _, err := ParseComposeProject(tc[0], tc[1]); err == nil {
			t.Errorf("Projekt %v angenommen", tc)
		}
	}
	if _, err := SystemctlUnit("restart", "ssh"); err == nil {
		t.Error("fremde Unit angenommen")
	}
	if !ValidTimezone("Europe/Berlin") || !ValidTimezone("America/Argentina/Buenos_Aires") || ValidTimezone("../etc/passwd") {
		t.Error("Zeitzonenprüfung falsch")
	}
}

func TestSmbCloseShareNames(t *testing.T) {
	for _, n := range []string{"", "*", "-x", " a", "a/b", "a;b", "a\nb", "IPC$", strings.Repeat("a", 49)} {
		if _, err := SmbCloseShare(n); err == nil {
			t.Errorf("%q angenommen", n)
		}
	}
}

// Die Docker-Verwaltung nimmt nur vollständige Kennungen und keine Schalter an.
func TestDockerBuilders(t *testing.T) {
	id := strings.Repeat("a", 64)
	for _, bad := range []string{"", "--force", "abc", id + "\n", "-f", "../x", "a b"} {
		for _, kind := range []string{DockerContainer, DockerNetwork} {
			if _, err := DockerRemove(kind, bad); err == nil {
				t.Errorf("%s rm %q angenommen", kind, bad)
			}
		}
		if _, err := ContainerAction(bad, "stop"); err == nil {
			t.Errorf("stop %q angenommen", bad)
		}
		if _, err := ContainerLogs(bad, 10); err == nil {
			t.Errorf("logs %q angenommen", bad)
		}
		if bad == "abc" {
			continue // als Name gültig
		}
		for _, kind := range []string{DockerImage, DockerVolume} {
			if _, err := DockerRemove(kind, bad); err == nil {
				t.Errorf("%s rm %q angenommen", kind, bad)
			}
		}
	}
	for _, action := range []string{"", "rm", "kill", "prune", "exec"} {
		if _, err := ContainerAction(id, action); err == nil {
			t.Errorf("Aktion %q angenommen", action)
		}
	}
	for _, kind := range []string{"", "system", "builder", "compose"} {
		if _, err := DockerList(kind); err == nil {
			t.Errorf("Liste %q angenommen", kind)
		}
		if _, err := DockerRemove(kind, id); err == nil {
			t.Errorf("Entfernen %q angenommen", kind)
		}
	}
	if _, err := ContainerLogs(id, MaxContainerLogLines+1); err == nil {
		t.Error("zu viele Zeilen angenommen")
	}
	// Alles, was von der festen Form abweicht, gilt als zerstörend.
	for _, args := range [][]string{
		{"container", "rm", "--force", id}, {"container", "stop", id, id}, {"container", "kill", id},
		{"container", "inspect", "--format", "{{json .}}", id}, {"container", "inspect", id},
		{"container", "logs", "--timestamps", "--tail", "all", id}, {"container", "logs", "--follow", id},
		{"volume", "ls"}, {"volume", "prune", "--force"}, {"volume", "inspect", "x"},
		{"network", "ls", "--format", "{{json .}}"}, {"network", "prune", "--force"},
		{"image", "ls"}, {"image", "prune", "--all", "--force"}, {"container", "prune", "--force"},
	} {
		if got := classify(Docker, args); got != Destroy {
			t.Errorf("docker %v ist %v", args, got)
		}
	}
}

func TestVMLimits(t *testing.T) {
	const id = "0123456789abcdef"
	unit := "oraos-vm@" + id + ".service"
	c := must(VMLimits(id, 150, CPUWeightHigh))(t)
	if want := []string{"set-property", "--runtime", unit, "CPUQuota=150%", "CPUWeight=400"}; !slices.Equal(c.Args(), want) || c.Class() != Change {
		t.Fatalf("%v %v", c.Args(), c.Class())
	}
	if c := must(VMLimits(id, 0, CPUWeightNormal))(t); c.Args()[3] != "CPUQuota=" || c.Class() != Change {
		t.Fatalf("ohne Grenze: %v", c.Args())
	}
	for _, bad := range [][2]int{{-1, 100}, {10_000_000, 100}, {100, 0}, {100, 10000}} {
		if _, err := VMLimits(id, bad[0], bad[1]); err == nil {
			t.Errorf("%v angenommen", bad)
		}
	}
	for _, args := range [][]string{
		{"set-property", unit, "CPUQuota=50%", "CPUWeight=100"},
		{"set-property", "--runtime", "smbd.service", "CPUQuota=50%", "CPUWeight=100"},
		{"set-property", "--runtime", unit, "CPUQuota=50%", "User=root"},
		{"set-property", "--runtime", unit, "DeviceAllow=/dev/sda", "CPUWeight=100"},
		{"set-property", "--runtime", unit, "CPUQuota=50%", "CPUWeight=100", "MemoryMax=1"},
	} {
		if got := classify(Systemctl, args); got != Destroy {
			t.Errorf("%v ist %v", args, got)
		}
	}
}

func TestVMCommands(t *testing.T) {
	const id = "0123456789abcdef"
	for _, bad := range []string{"", "*", id + ".service", id + "\n", "../" + id, "--help"} {
		if _, err := VMCommand(bad, "start"); err == nil {
			t.Errorf("Start mit %q", bad)
		}
		if _, err := VMStatus(id, bad); err == nil {
			t.Errorf("Status mit %q", bad)
		}
	}
	if _, err := VMCommand(id, "restart"); err == nil {
		t.Error("Neustart ohne Bestätigung")
	}
	if _, err := VMStatus(); err == nil {
		t.Error("Leere Abfrage")
	}
	if must(VMStatus(id))(t).Class() != ReadOnly || must(VMCommand(id, "start"))(t).Class() != Change || must(VMCommand(id, "stop"))(t).Class() != Destroy {
		t.Fatal("VM-Befehl falsch eingestuft")
	}
}

func TestPoolSpaceListsOnlyRoots(t *testing.T) {
	args := ZfsListPoolSpace().Args()
	i := slices.Index(args, "-d")
	if i < 0 || i+1 >= len(args) || args[i+1] != "0" {
		t.Errorf("pool space walks child datasets: %q", args)
	}
	for _, cmd := range []Cmd{ZfsListAll(), ZfsListFiles()} {
		if slices.Contains(cmd.Args(), "-d") {
			t.Errorf("missing child datasets: %q", cmd.Args())
		}
	}
}
