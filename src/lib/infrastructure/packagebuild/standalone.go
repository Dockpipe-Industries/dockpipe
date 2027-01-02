package packagebuild

import (
	"crypto/sha256"
	"fmt"
	"io"
	"strings"
)

// VerifyStandalone checks the same executable bytes at packaging and launch.
func VerifyStandalone(payload io.Reader, expected string) error {
	digest := sha256.New()
	size, err := io.Copy(digest, payload)
	if err != nil {
		return err
	}

	if size == 0 || !strings.EqualFold(fmt.Sprintf("%x", digest.Sum(nil)), expected) {
		return fmt.Errorf("standalone executable empty or digest mismatch")
	}

	return nil
}
