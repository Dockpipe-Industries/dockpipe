package remote

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"

	"dockpipe/src/lib/infrastructure"

	jose "github.com/go-jose/go-jose/v4"
)

// Pin a separate key to each exact issuer. Concurrent first starts may race to
// create it, but exclusive publication makes every successful reader use the winner.
func builtinOIDCSigningKey(root, issuer string) (jose.Signer, jose.JSONWebKey, error) {
	var public jose.JSONWebKey
	if err := PrivateDirectory(root); err != nil {
		return nil, public, err
	}

	path := filepath.Join(root, "oidc-signing-"+Hash(issuer)+".json")
	var der []byte
	// A 2048-bit PKCS#1 private key and its JSON base64 envelope fit in 2 KiB.
	const maxKeyFile = 2 << 10
	err := readPrivateBounded(path, &der, maxKeyFile)
	if errors.Is(err, os.ErrNotExist) {
		key, err := rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			return nil, public, err
		}

		der = x509.MarshalPKCS1PrivateKey(key)
		err = infrastructure.WritePrivateJSONExclusive(path, der)
		if errors.Is(err, os.ErrExist) {
			err = readPrivateBounded(path, &der, maxKeyFile)
		}
		if err != nil {
			return nil, public, err
		}
	} else if err != nil {
		return nil, public, err
	}

	key, err := x509.ParsePKCS1PrivateKey(der)
	if err != nil || key.N.BitLen() != 2048 {
		return nil, public, errors.New("invalid built-in OIDC signing key")
	}

	public = jose.JSONWebKey{Key: &key.PublicKey, Algorithm: string(jose.RS256), Use: "sig"}
	thumbprint, err := public.Thumbprint(crypto.SHA256)
	if err != nil {
		return nil, public, err
	}
	public.KeyID = base64.RawURLEncoding.EncodeToString(thumbprint)

	options := new(jose.SignerOptions).WithType("JWT").WithHeader("kid", public.KeyID)
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: key}, options)
	return signer, public, err
}
