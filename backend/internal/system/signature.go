package system

import (
	"crypto/ed25519"
	"crypto/x509"
	_ "embed"
	"encoding/pem"
)

// Der Vertrauensanker stammt aus der installierten Version.
//
//go:embed release.pub
var releasePEM []byte

func releaseKey() ed25519.PublicKey {
	block, _ := pem.Decode(releasePEM)
	if block == nil {
		return nil
	}
	key, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return nil
	}
	pub, _ := key.(ed25519.PublicKey)
	return pub
}
