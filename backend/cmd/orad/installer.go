package main

import (
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"oraos/internal/auth"
	"oraos/internal/disks"
	"oraos/internal/installer"
	"oraos/internal/sysexec"
	"oraos/internal/tlsutil"
	"oraos/internal/version"
)

// „orad installer“ ist der grafische Installer auf dem Installationsmedium.
// Er läuft statt orad, wenn die Kernel-Kommandozeile oraos.install enthält
// (Eintrag „oraOS installieren“ im Startmenü des Mediums):
//
//   - Am Gerät zeigt ein Kiosk-Browser (Cage + Firefox ESR) http://127.0.0.1:8090 –
//     nur über Loopback erreichbar und ohne Anmeldung.
//   - Im Netzwerk ist er über HTTPS (Port 443) mit einem Zugangscode
//     erreichbar. Den Code zeigen Kiosk und Konsole an; oraos.code=XXXX-XXXX
//     gibt ihn vor (z. B. für automatische Tests), oraos.noremote schaltet
//     den Fernzugriff ab.
const (
	installerDataDir  = "/run/oraos-installer"
	installerCmdline  = "/proc/cmdline"
	installerSysNet   = "/sys/class/net"
	installerZoneinfo = "/usr/share/zoneinfo"
	installerPower    = 3 * time.Second
	partWaitTimeout   = 30 * time.Second
)

// installerCodeRe: so sieht ein brauchbarer Zugangscode nach
// auth.NormalizeSetupCode aus (mindestens 8 Zeichen, 40 Bit bei Zufall).
var installerCodeRe = regexp.MustCompile(`^[A-Z0-9]{8,32}$`)

// bootOptions sind die Installer-Einstellungen der Kernel-Kommandozeile.
type bootOptions struct {
	code     string // roh, wie angegeben ("" = keiner)
	noRemote bool
}

// parseCmdline liest oraos.code= und oraos.noremote aus der
// Kernel-Kommandozeile.
func parseCmdline(s string) bootOptions {
	var o bootOptions
	for _, f := range strings.Fields(s) {
		switch {
		case strings.HasPrefix(f, "oraos.code="):
			o.code = strings.TrimPrefix(f, "oraos.code=")
		case f == "oraos.noremote":
			o.noRemote = true
		}
	}
	return o
}

// installerCode wählt den Zugangscode: "" bei oraos.noremote, sonst der
// vorgegebene (falls brauchbar) oder ein zufälliger. warn erklärt, warum ein
// vorgegebener Code verworfen wurde.
func installerCode(o bootOptions) (code, warn string, err error) {
	if o.noRemote {
		return "", "", nil
	}
	if o.code != "" {
		if n := auth.NormalizeSetupCode(o.code); installerCodeRe.MatchString(n) {
			return installer.FormatCode(n), "", nil
		}
		warn = "oraos.code ist unbrauchbar (8 bis 32 Buchstaben/Ziffern), es gilt ein zufälliger Code"
	}
	code, err = auth.NewSetupCode()
	return code, warn, err
}

// runInstaller startet den Installer (Unterbefehl „orad installer“).
func runInstaller(args []string) int {
	fs := flag.NewFlagSet("orad installer", flag.ContinueOnError)
	dev := fs.Bool("dev", false, "Entwicklungsmodus: simuliertes System, es wird nichts installiert")
	listenLocal := fs.String("listen-local", "127.0.0.1:8090", "Adresse für den Kiosk-Browser (nur Loopback)")
	listenRemote := fs.String("listen-remote", ":443", "HTTPS-Adresse für den Fernzugriff (leer = aus; mit -dev 127.0.0.1:8443)")
	dataDir := fs.String("data-dir", "", "Arbeitsordner (Standard "+installerDataDir+", mit -dev ein temporärer Ordner)")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(os.Stderr, "orad installer: unerwartetes Argument %q\n", fs.Arg(0))
		return 2
	}
	remoteSet := false
	fs.Visit(func(f *flag.Flag) { remoteSet = remoteSet || f.Name == "listen-remote" })
	if *dev && !remoteSet {
		*listenRemote = "127.0.0.1:8443"
	}

	log := slog.New(slog.NewTextHandler(os.Stderr, nil)).With("dienst", "installer")
	if err := checkLoopbackListen(*listenLocal); err != nil {
		log.Error("Ungültige Adresse für den Kiosk-Browser", "err", err)
		return 2
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Arbeitsordner und Umgebung (echt oder simuliert).
	dir := *dataDir
	var env installer.Env
	var opts bootOptions
	if *dev {
		if dir == "" {
			d, err := os.MkdirTemp("", "oraos-installer-dev-")
			if err != nil {
				log.Error("Temporärer Ordner", "err", err)
				return 1
			}
			defer os.RemoveAll(d)
			dir = d
		}
		ds, err := installer.NewDevSystem(dir)
		if err != nil {
			log.Error("Simulation konnte nicht angelegt werden", "err", err)
			return 1
		}
		env = ds.Env()
	} else {
		if dir == "" {
			dir = installerDataDir
		}
		raw, err := os.ReadFile(installerCmdline)
		if err != nil {
			log.Warn("Kernel-Kommandozeile nicht lesbar", "err", err)
		}
		opts = parseCmdline(string(raw))
		runner := sysexec.NewExec(log)
		env = installer.Env{
			Run:         runner,
			Disks:       installerScanner(runner, log),
			ZoneinfoDir: installerZoneinfo,
			WaitParts:   func(ctx context.Context, d sysexec.ByID) error { return waitParts(ctx, d, partWaitTimeout) },
			Used:        statfsUsed,
			NICs:        physicalNICs(installerSysNet),
			PowerDelay:  installerPower,
		}
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		log.Error("Arbeitsordner", "dir", dir, "err", err)
		return 1
	}
	env.Now = time.Now
	env.Log = log
	env.Version = version.Version

	code, warn, err := installerCode(opts)
	if err != nil {
		log.Error("Zugangscode", "err", err)
		return 1
	}
	if warn != "" {
		log.Warn(warn)
	}
	if *listenRemote == "" {
		code = ""
	}

	// Kiosk (Loopback, ohne Anmeldung) – ohne ihn geht nichts.
	lnLocal, err := net.Listen("tcp", *listenLocal)
	if err != nil {
		log.Error("Adresse für den Kiosk-Browser belegt", "addr", *listenLocal, "err", err)
		return 1
	}

	// Fernzugriff (HTTPS mit Zugangscode): Zertifikat und Listener vorab, damit
	// der Kiosk nur einen Zugang anzeigt, der wirklich erreichbar ist.
	var lnRemote net.Listener
	var cert tls.Certificate
	var fingerprint string
	remotePort := listenPort(*listenRemote)
	if code != "" {
		host, _ := os.Hostname()
		names := uniqueNames(host, host+".local", "oraos", "oraos.local")
		cert, err = tlsutil.Ensure(filepath.Join(dir, "tls"), names, tlsutil.LocalIPs(), time.Now())
		if err == nil {
			lnRemote, err = net.Listen("tcp", *listenRemote)
		}
		if err != nil {
			// Am Gerät geht es trotzdem weiter.
			log.Error("Fernzugriff nicht möglich", "addr", *listenRemote, "err", err)
			code = ""
		} else {
			fingerprint = tlsutil.Fingerprint(cert)
			log.Info("Fernzugriff bereit", "addr", lnRemote.Addr().String(), "sha256", fingerprint)
			if *dev {
				log.Info("Zugangscode (nur Entwicklung)", "code", code)
			}
		}
	}

	in := installer.New(env)
	defer in.Close()
	remoteAddr := *listenRemote
	srv := installer.NewServer(installer.ServerConfig{
		Installer: in,
		Code:      code,
		Log:       log,
		Access: func() installer.Access {
			return installer.Access{URLs: accessURLs(remoteAddr, tlsutil.LocalIPs()), Fingerprint: fingerprint}
		},
	})

	errc := make(chan error, 2)
	local := newInstallerHTTP(srv.Local(), log)
	servers := []*http.Server{local}
	go func() { errc <- serveHTTP(local, lnLocal, false) }()
	log.Info("Installer bereit", "kiosk", "http://"+lnLocal.Addr().String(), "version", version.Version)
	if lnRemote != nil {
		remote := newInstallerHTTP(srv.Remote(), log)
		remote.TLSConfig = tlsutil.Config(cert)
		servers = append(servers, remote)
		go func() { errc <- serveHTTP(remote, lnRemote, true) }()
	}

	// Konsole: Adresse und Code (nicht im Entwicklungsmodus).
	if !*dev {
		if err := writeIssueFile(issuePath, agettyReload, installerIssueText(code, fingerprint, remotePort)); err != nil {
			log.Warn("Konsolentext konnte nicht geschrieben werden", "err", err)
		}
		defer os.Remove(issuePath)
	}

	rc := 0
	select {
	case <-ctx.Done():
	case err := <-errc:
		log.Error("HTTP-Server beendet", "err", err)
		rc = 1
	}
	sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for _, s := range servers {
		_ = s.Shutdown(sctx)
	}
	return rc
}

// newInstallerHTTP erzeugt einen http.Server mit festen Zeitgrenzen.
func newInstallerHTTP(h http.Handler, log *slog.Logger) *http.Server {
	return &http.Server{
		Handler:           h,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    64 << 10,
		ErrorLog:          slog.NewLogLogger(log.Handler(), slog.LevelDebug),
	}
}

// serveHTTP bedient ln bis zum Shutdown (dann nil).
func serveHTTP(s *http.Server, ln net.Listener, useTLS bool) error {
	var err error
	if useTLS {
		err = s.ServeTLS(ln, "", "")
	} else {
		err = s.Serve(ln)
	}
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// checkLoopbackListen stellt sicher, dass der Kiosk-Zugang (ohne Anmeldung)
// nur auf Loopback lauscht.
func checkLoopbackListen(addr string) error {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return err
	}
	if host == "localhost" {
		return nil
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		return nil
	}
	return fmt.Errorf("%q ist keine Loopback-Adresse (z. B. 127.0.0.1:8090)", addr)
}

// accessURLs bildet die Adressen für den Fernzugriff (IPv4 zuerst). Lauscht
// der Server auf einer festen Adresse, gilt nur diese.
func accessURLs(listen string, ips []net.IP) []string {
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		return []string{}
	}
	suffix := ""
	if port != "443" {
		suffix = ":" + port
	}
	if ip := net.ParseIP(host); ip != nil && !ip.IsUnspecified() {
		ips = []net.IP{ip}
	} else if host != "" && ip == nil {
		return []string{"https://" + host + suffix}
	}
	v4, v6 := []string{}, []string{}
	for _, ip := range ips {
		if ip == nil || ip.IsUnspecified() || ip.IsLinkLocalUnicast() || (ip.IsLoopback() && host == "") {
			continue
		}
		if ip4 := ip.To4(); ip4 != nil {
			v4 = append(v4, "https://"+ip4.String()+suffix)
		} else {
			v6 = append(v6, "https://["+ip.String()+"]"+suffix)
		}
	}
	return append(v4, v6...)
}

// uniqueNames entfernt leere und doppelte Namen (Reihenfolge bleibt).
func uniqueNames(names ...string) []string {
	var out []string
	for _, n := range names {
		if n == "" || n == ".local" || slices.Contains(out, n) {
			continue
		}
		out = append(out, n)
	}
	return out
}

// physicalNICs liefert die Netzwerkkarten mit Gerät (ohne lo, Brücken,
// virtuelle Schnittstellen und WLAN), sortiert.
func physicalNICs(sysNet string) []string {
	entries, err := os.ReadDir(sysNet)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		name := e.Name()
		if name == "lo" {
			continue
		}
		if _, err := os.Stat(filepath.Join(sysNet, name, "device")); err != nil {
			continue // virtuell
		}
		if _, err := os.Stat(filepath.Join(sysNet, name, "wireless")); err == nil {
			continue // WLAN braucht Zugangsdaten, DHCP allein hilft nicht
		}
		out = append(out, name)
	}
	slices.Sort(out)
	return out
}

// statfsUsed liefert die belegten Bytes des Dateisystems unter path.
func statfsUsed(path string) (uint64, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0, err
	}
	return (st.Blocks - st.Bfree) * uint64(st.Bsize), nil
}

// waitParts wartet, bis udev die drei Partitionen der Zielplatte unter
// /dev/disk/by-id angelegt hat.
func waitParts(ctx context.Context, d sysexec.ByID, timeout time.Duration) error {
	var parts []string
	for n := 1; n <= 3; n++ {
		p, err := sysexec.PartOf(d, n)
		if err != nil {
			return err
		}
		parts = append(parts, string(p))
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	tick := time.NewTicker(200 * time.Millisecond)
	defer tick.Stop()
	for {
		missing := ""
		for _, p := range parts {
			if _, err := os.Stat(p); err != nil {
				missing = p
				break
			}
		}
		if missing == "" {
			return nil
		}
		select {
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return fmt.Errorf("Partition %s ist nach %s nicht erschienen", missing, timeout)
			}
			return ctx.Err()
		case <-tick.C:
		}
	}
}

// installerScanner ist die Platteninventur im Live-System: / ist dort ein
// overlay, die Systemplatte ist das Installationsmedium unter
// sysexec.LiveMedium. Ohne diese Angabe wäre jede Platte gesperrt.
func installerScanner(run sysexec.Runner, log *slog.Logger) *disks.Scanner {
	s := disks.NewScanner(run, false, log)
	s.LiveMedium = sysexec.LiveMedium
	return s
}
