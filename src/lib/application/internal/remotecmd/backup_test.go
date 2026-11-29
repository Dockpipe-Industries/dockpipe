package remotecmd

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestBrokerBackupPassphraseStdin(t *testing.T) {
	for _, text := range []string{"test phrase with spaces ", "test phrase with spaces \n", "test phrase with spaces \r\n"} {
		value, err := readBrokerBackupPassphrase(strings.NewReader(text))
		if err != nil || string(value) != "test phrase with spaces " {
			t.Fatalf("invalid passphrase framing result: length %d, %v", len(value), err)
		}
	}
	for _, text := range []string{"different\npassphrases\n", "bad\x00input", strings.Repeat("y", 1025)} {
		if _, err := readBrokerBackupPassphrase(strings.NewReader(text)); err == nil {
			t.Fatal("accepted invalid backup passphrase input")
		}
	}
}

func TestBrokerBackupCommandContracts(t *testing.T) {
	for _, command := range []string{"backup", "backup-restore"} {
		if err := Run([]string{command, "-h"}, nil); err != nil {
			t.Fatalf("could not display help for %s: %v", command, err)
		}
	}
	if err := Run([]string{"backup", "--passphrase-stdin"}, nil); err == nil || !strings.Contains(err.Error(), "--output") {
		t.Fatalf("backup did not require an output destination: %v", err)
	}
	output := filepath.Join(t.TempDir(), "restored")
	if err := Run([]string{"backup-restore", "--destination", output}, nil); err == nil || !strings.Contains(err.Error(), "--input") {
		t.Fatalf("backup restore did not require an encrypted input: %v", err)
	}
}
