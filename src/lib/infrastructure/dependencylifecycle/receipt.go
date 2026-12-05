package dependencylifecycle

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"

	"dockpipe/src/lib/domain/dependency"
	"dockpipe/src/lib/infrastructure"
)

// ReadInventory rejects links, devices, trailing data and unknown wire fields.
// Caller-supplied reports are evidence, not authenticated approval or history.
func ReadInventory(path string) (dependency.Inventory, error) {
	var inventory dependency.Inventory
	err := readReceipt(path, &inventory)
	return inventory, err
}

type PublishedInventory struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
	Bytes  int    `json:"bytes"`
}

// WriteInventory publishes a complete bounded receipt without overwriting any file.
func WriteInventory(path string, inventory dependency.Inventory) (PublishedInventory, error) {
	if !filepath.IsAbs(path) {
		return PublishedInventory{}, errors.New("dependency inventory output must be an absolute file path")
	}
	if err := inventory.Validate(time.Now()); err != nil {
		return PublishedInventory{}, err
	}

	var encoded bytes.Buffer
	encoder := json.NewEncoder(&encoded)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(inventory); err != nil {
		return PublishedInventory{}, err
	}
	raw := encoded.Bytes()
	if len(raw) > dependency.MaxInventoryBytes {
		return PublishedInventory{}, errors.New("encoded dependency inventory exceeds its bound")
	}
	if err := infrastructure.WritePrivateBytesExclusive(path, raw); err != nil {
		return PublishedInventory{}, err
	}

	digest := sha256.Sum256(raw)
	return PublishedInventory{Path: path, SHA256: hex.EncodeToString(digest[:]), Bytes: len(raw)}, nil
}

func readReceipt(path string, target any) error {
	before, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !before.Mode().IsRegular() || before.Size() > dependency.MaxInventoryBytes {
		return errors.New("dependency receipt must be a bounded regular file")
	}
	file, err := openReceipt(path)
	if err != nil {
		return err
	}
	defer file.Close()
	after, err := file.Stat()
	if err != nil || !os.SameFile(before, after) {
		return errors.New("dependency receipt changed before opening")
	}
	data, err := io.ReadAll(io.LimitReader(file, dependency.MaxInventoryBytes+1))
	if err != nil {
		return err
	}
	if len(data) > dependency.MaxInventoryBytes {
		return errors.New("dependency receipt exceeds its bound")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return errors.New("dependency receipt contains trailing data")
	}
	return nil
}
