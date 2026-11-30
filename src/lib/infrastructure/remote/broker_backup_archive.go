package remote

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/binary"
	"errors"

	"golang.org/x/crypto/argon2"
)

const (
	brokerBackupMagic     = "DCKPBRK\x01"
	brokerBackupSaltBytes = 16
	brokerBackupNonceSize = 12
	brokerBackupHeader    = len(brokerBackupMagic) + brokerBackupSaltBytes + brokerBackupNonceSize
	brokerBackupTagSize   = 16

	// The broker retains replay protection and payloads across jobs. Cap the
	// full snapshot independently of the limits on each stored record.
	maxBrokerBackupPlaintext = 256 << 20
	maxBrokerBackupBytes     = maxBrokerBackupPlaintext + brokerBackupHeader + brokerBackupTagSize
	maxBrokerBackupMembers   = 16_384
	brokerBackupMemberHeader = 6 // uint16 path bytes and uint32 contents bytes
	maxBrokerBackupNameBytes = len(brokerBackupAckPrefix) + 64 + len(".json")
)

type brokerBackupMember struct {
	name string
	data []byte
}

func brokerBackupCipher(passphrase, salt []byte) (cipher.AEAD, error) {
	// These parameters are fixed by archive version. Input cannot increase
	// the memory cost or induce repeated key derivation.
	key := argon2.IDKey(passphrase, salt, 3, 64*1024, 4, 32)
	defer clear(key)

	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func sealBrokerBackup(plaintext, passphrase []byte) ([]byte, []byte, error) {
	header := make([]byte, brokerBackupHeader)
	copy(header, brokerBackupMagic)
	if _, err := rand.Read(header[len(brokerBackupMagic):]); err != nil {
		return nil, nil, err
	}

	salt := header[len(brokerBackupMagic) : len(brokerBackupMagic)+brokerBackupSaltBytes]
	nonce := header[len(brokerBackupMagic)+brokerBackupSaltBytes:]
	box, err := brokerBackupCipher(passphrase, salt)
	if err != nil {
		return nil, nil, err
	}
	return header, box.Seal(plaintext[:0], nonce, plaintext, header), nil
}

func openBrokerBackup(archive, passphrase []byte) ([]byte, error) {
	if len(archive) < brokerBackupHeader+brokerBackupTagSize || len(archive) > maxBrokerBackupBytes ||
		string(archive[:len(brokerBackupMagic)]) != brokerBackupMagic {
		return nil, errors.New("invalid or unsupported broker backup format")
	}

	header, encrypted := archive[:brokerBackupHeader], archive[brokerBackupHeader:]
	salt := header[len(brokerBackupMagic) : len(brokerBackupMagic)+brokerBackupSaltBytes]
	nonce := header[len(brokerBackupMagic)+brokerBackupSaltBytes:]
	box, err := brokerBackupCipher(passphrase, salt)
	if err != nil {
		return nil, err
	}
	plaintext, err := box.Open(encrypted[:0], nonce, encrypted, header)
	if err != nil {
		return nil, errors.New("backup authentication failed: incorrect passphrase or damaged backup")
	}
	return plaintext, nil
}

func appendBrokerBackupMember(archive []byte, name string, data []byte) ([]byte, error) {
	nameBytes, dataBytes := len(name), len(data)
	if nameBytes == 0 || nameBytes > maxBrokerBackupNameBytes {
		return archive, errors.New("invalid broker backup member name length")
	}
	if dataBytes > maxBrokerBackupPlaintext ||
		len(archive) > maxBrokerBackupPlaintext-brokerBackupMemberHeader-nameBytes-dataBytes {
		return archive, errors.New("broker backup exceeds the 256 MiB snapshot limit")
	}

	archive = binary.BigEndian.AppendUint16(archive, uint16(nameBytes))
	archive = binary.BigEndian.AppendUint32(archive, uint32(dataBytes))
	archive = append(archive, name...)
	return append(archive, data...), nil
}

func decodeBrokerBackup(plaintext []byte) ([]brokerBackupMember, error) {
	members := make([]brokerBackupMember, 0, 8)
	seen := make(map[string]bool)

	for len(plaintext) != 0 {
		if len(members) == maxBrokerBackupMembers {
			return nil, errors.New("broker backup exceeds its member limit")
		}
		if len(plaintext) < brokerBackupMemberHeader {
			return nil, errors.New("truncated broker backup member header")
		}

		nameBytes := int(binary.BigEndian.Uint16(plaintext))
		dataBytes := int(binary.BigEndian.Uint32(plaintext[2:]))
		plaintext = plaintext[brokerBackupMemberHeader:]
		if nameBytes == 0 || nameBytes > maxBrokerBackupNameBytes || dataBytes <= 0 || nameBytes > len(plaintext) || dataBytes > len(plaintext)-nameBytes {
			return nil, errors.New("invalid broker backup member length")
		}

		name := string(plaintext[:nameBytes])
		limit := brokerBackupMemberLimit(name)
		if limit == 0 || int64(dataBytes) > limit || seen[name] {
			return nil, errors.New("invalid or duplicate broker backup member")
		}

		end := nameBytes + dataBytes
		members = append(members, brokerBackupMember{name: name, data: plaintext[nameBytes:end]})
		seen[name] = true
		plaintext = plaintext[end:]
	}

	return members, nil
}
