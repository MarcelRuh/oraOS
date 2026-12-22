package sysexec

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"syscall"

	"golang.org/x/sys/unix"
)

// TerminalLogin läuft ausschließlich in oraos-terminal@.service. Der
// Webdienst erhält nur die Masterseite, nie einen angemeldeten Prozess.
// Linux prüft Benutzername, Passwort, PAM-Regeln und die Login-Shell.
func TerminalLogin() error {
	peer, err := unix.GetsockoptUcred(0, unix.SOL_SOCKET, unix.SO_PEERCRED)
	if err != nil || peer.Uid != 0 || os.Geteuid() != 0 {
		return errors.New("Terminal benötigt den lokalen Systemdienst")
	}
	login := programs[terminalLogin]
	if err := NewExec(nil).checkBinary(login); err != nil {
		return err
	}
	master, slave, err := openPTY()
	if err != nil {
		return err
	}
	// Kein Benutzername, keine Optionen und keine Umgebung aus dem Web.
	cmd := exec.Command(login)
	cmd.Env = []string{"TERM=xterm-256color", "LANG=C.UTF-8", "PATH=/usr/bin:/bin"}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = slave, slave, slave
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}
	err = cmd.Start()
	slave.Close()
	if err != nil {
		master.Close()
		return err
	}
	err = unix.Sendmsg(0, []byte{'T'}, unix.UnixRights(int(master.Fd())), nil, 0)
	// Nur orad hält den Master offen. Beim Trennen folgt ein TTY-Hangup.
	master.Close()
	if err != nil {
		_ = cmd.Process.Kill()
	}
	_ = cmd.Wait()
	return err
}

func openPTY() (*os.File, *os.File, error) {
	m, err := os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		return nil, nil, err
	}
	fd := int(m.Fd())
	n, err := unix.IoctlGetInt(fd, unix.TIOCGPTN)
	if err == nil {
		err = unix.IoctlSetPointerInt(fd, unix.TIOCSPTLCK, 0)
	}
	if err == nil {
		err = unix.IoctlSetWinsize(fd, unix.TIOCSWINSZ, &unix.Winsize{Row: 24, Col: 80})
	}
	if err != nil {
		m.Close()
		return nil, nil, err
	}
	s, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		m.Close()
		return nil, nil, err
	}
	return m, s, nil
}
