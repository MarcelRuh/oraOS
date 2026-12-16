// Package auth: Anmeldung, Sitzungen, Einrichtungs-Code und Sperre nach
// Fehlversuchen (Regel 7, ARCHITECTURE.md §4).
package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
)

// Argon2id-Parameter (Regel 7). Sie stehen in jedem Hash; werden sie später
// erhöht, rechnet Login den Hash beim nächsten Anmelden neu.
const (
	ArgonMemory  = 64 * 1024 // KiB = 64 MiB
	ArgonTime    = 3
	ArgonThreads = 2
	argonKeyLen  = 32
	argonSaltLen = 16
)

// Grenzen für Passwörter (keine Zusammensetzungsregeln).
const (
	MinPasswordRunes = 10
	MaxPasswordBytes = 1024 // schützt vor riesigen Eingaben (Hashing-Aufwand)
)

// Obergrenzen beim Prüfen gespeicherter Hashes: Ein manipulierter Eintrag
// in der Datenbank soll orad nicht mit absurden Parametern lahmlegen.
const (
	maxVerifyMemory  = 1 << 20 // 1 GiB
	maxVerifyTime    = 16
	maxVerifyThreads = 16
)

var b64 = base64.RawStdEncoding

// hashParams sind die Parameter für neue Hashes. Nur Tests setzen sie herab.
var hashParams = struct {
	memory, time uint32
	threads      uint8
}{ArgonMemory, ArgonTime, ArgonThreads}

// ErrBadHash: Der gespeicherte Hash ist kein gültiger Argon2id-PHC-String.
var ErrBadHash = errors.New("auth: ungültiger Passwort-Hash")

// CheckPassword prüft die Passwort-Regeln und liefert eine Meldung für Menschen.
func CheckPassword(pw string) error {
	switch {
	case !utf8.ValidString(pw):
		return errors.New("Das Passwort enthält ungültige Zeichen.")
	case len(pw) > MaxPasswordBytes:
		return fmt.Errorf("Das Passwort ist zu lang (höchstens %d Zeichen).", MaxPasswordBytes)
	case utf8.RuneCountInString(pw) < MinPasswordRunes:
		return fmt.Errorf("Das Passwort braucht mindestens %d Zeichen.", MinPasswordRunes)
	}
	return nil
}

// HashPassword erzeugt einen Argon2id-Hash im PHC-Format:
// $argon2id$v=19$m=65536,t=3,p=2$<salt>$<hash>
func HashPassword(pw string) (string, error) {
	salt := make([]byte, argonSaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	hp := hashParams
	key := argon2.IDKey([]byte(pw), salt, hp.time, hp.memory, hp.threads, argonKeyLen)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, hp.memory, hp.time, hp.threads, b64.EncodeToString(salt), b64.EncodeToString(key)), nil
}

type phc struct {
	memory  uint32
	time    uint32
	threads uint8
	salt    []byte
	key     []byte
}

func parsePHC(s string) (phc, error) {
	var p phc
	parts := strings.Split(s, "$")
	// "", "argon2id", "v=19", "m=…,t=…,p=…", salt, key
	if len(parts) != 6 || parts[0] != "" || parts[1] != "argon2id" || parts[2] != "v="+strconv.Itoa(argon2.Version) {
		return p, ErrBadHash
	}
	var m, t, th uint64
	for _, kv := range strings.Split(parts[3], ",") {
		k, v, ok := strings.Cut(kv, "=")
		if !ok {
			return p, ErrBadHash
		}
		n, err := strconv.ParseUint(v, 10, 32)
		if err != nil {
			return p, ErrBadHash
		}
		switch k {
		case "m":
			m = n
		case "t":
			t = n
		case "p":
			th = n
		default:
			return p, ErrBadHash
		}
	}
	if m < 8 || m > maxVerifyMemory || t < 1 || t > maxVerifyTime || th < 1 || th > maxVerifyThreads {
		return p, ErrBadHash
	}
	salt, err1 := b64.DecodeString(parts[4])
	key, err2 := b64.DecodeString(parts[5])
	if err1 != nil || err2 != nil || len(salt) < 8 || len(salt) > 64 || len(key) < 16 || len(key) > 64 {
		return p, ErrBadHash
	}
	return phc{memory: uint32(m), time: uint32(t), threads: uint8(th), salt: salt, key: key}, nil
}

// VerifyPassword vergleicht in konstanter Zeit. rehash=true heißt, der Hash
// nutzt schwächere Parameter als die aktuellen und sollte neu berechnet werden.
func VerifyPassword(hash, pw string) (ok, rehash bool, err error) {
	p, err := parsePHC(hash)
	if err != nil {
		return false, false, err
	}
	key := argon2.IDKey([]byte(pw), p.salt, p.time, p.memory, p.threads, uint32(len(p.key)))
	if subtle.ConstantTimeCompare(key, p.key) != 1 {
		return false, false, nil
	}
	hp := hashParams
	rehash = p.memory < hp.memory || p.time < hp.time || p.threads < hp.threads || len(p.key) < argonKeyLen
	return true, rehash, nil
}

// Benutzernamen: wie Linux-Konten (für spätere Samba-Freigaben), klein,
// beginnt mit einem Buchstaben, höchstens 32 Zeichen.
var userNameRe = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)

// reservedNames sind Systemkonten von Debian und oraOS.
var reservedNames = map[string]bool{
	"root": true, "daemon": true, "bin": true, "sys": true, "sync": true, "games": true,
	"man": true, "lp": true, "mail": true, "news": true, "uucp": true, "proxy": true,
	"www-data": true, "backup": true, "list": true, "irc": true, "gnats": true, "nobody": true,
	"nogroup": true, "messagebus": true, "avahi": true, "sshd": true, "polkitd": true,
	"orad": true, "oraos": true, "docker": true, "system": true, "samba": true, "smbd": true,
	"ntp": true, "dnsmasq": true, "postfix": true, "admins": true, "users": true, "guest": true,
}

// CheckUserName prüft einen neuen Benutzernamen.
func CheckUserName(name string) error {
	if !userNameRe.MatchString(name) {
		return errors.New("Der Name darf nur Kleinbuchstaben, Ziffern, - und _ enthalten, muss mit einem Buchstaben beginnen und höchstens 32 Zeichen lang sein.")
	}
	if reservedNames[name] || strings.HasPrefix(name, "systemd-") || strings.HasPrefix(name, "_") {
		return fmt.Errorf("Der Name „%s“ ist für das System reserviert.", name)
	}
	return nil
}
