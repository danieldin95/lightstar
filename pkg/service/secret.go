package service

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"os"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/danieldin95/lightstar/pkg/schema"
)

// secretRecord is the persisted form: the private key is AES-GCM encrypted.
type secretRecord struct {
	schema.Secret
	PrivateKey string `json:"privateKey,omitempty"` // base64(nonce || ciphertext); absent for public-only keys
}

// Secrets stores deploy keys and the server master key used to encrypt them.
type Secrets struct {
	Lock    sync.RWMutex
	File    string
	KeyFile string
	Items   map[string]*secretRecord `json:"secrets"`
	key     []byte
	dirty   bool
}

func (s *Secrets) ensureKeyLocked() error {
	if len(s.key) > 0 {
		return nil
	}
	if s.KeyFile == "" {
		return fmt.Errorf("secret key file is not configured")
	}
	data, err := os.ReadFile(s.KeyFile)
	if err == nil {
		if len(data) != 32 {
			return fmt.Errorf("secret key %q must be 32 bytes", s.KeyFile)
		}
		s.key = append([]byte{}, data...)
		return nil
	}
	if !os.IsNotExist(err) {
		return err
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return err
	}
	if err := os.WriteFile(s.KeyFile, key, 0600); err != nil {
		return err
	}
	s.key = key
	return nil
}

func (s *Secrets) Load(file, keyFile string) error {
	s.Lock.Lock()
	defer s.Lock.Unlock()
	s.File = file
	s.KeyFile = keyFile
	s.Items = make(map[string]*secretRecord)
	if err := s.ensureKeyLocked(); err != nil {
		return err
	}
	data, err := os.ReadFile(file)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if err := json.Unmarshal(data, &s.Items); err != nil {
		s.Items = make(map[string]*secretRecord)
		return err
	}
	if s.Items == nil {
		s.Items = make(map[string]*secretRecord)
	}
	for _, record := range s.Items {
		if record != nil {
			if fingerprint, err := publicKeyFingerprint(record.PublicKey); err == nil {
				record.Fingerprint = fingerprint
			}
		}
	}
	return nil
}

func (s *Secrets) Save() error {
	s.Lock.Lock()
	defer s.Lock.Unlock()
	return s.saveLocked()
}

func (s *Secrets) saveLocked() error {
	if s.File == "" {
		return nil
	}
	return savePrivateJSON(s.File, s.Items)
}

func (s *Secrets) seal(plain []byte) (string, error) {
	block, err := aes.NewCipher(s.key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	out := append(nonce, gcm.Seal(nil, nonce, plain, nil)...)
	return base64.StdEncoding.EncodeToString(out), nil
}

func (s *Secrets) open(sealed string) ([]byte, error) {
	raw, err := base64.StdEncoding.DecodeString(sealed)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(s.key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	if len(raw) < gcm.NonceSize() {
		return nil, fmt.Errorf("encrypted secret is truncated")
	}
	return gcm.Open(nil, raw[:gcm.NonceSize()], raw[gcm.NonceSize():], nil)
}

// CreateDeployKey generates an ed25519 key pair, stores the encrypted private
// key, and returns the public half for registration at the git host.
func (s *Secrets) CreateDeployKey(name string) (schema.Secret, error) {
	name = strings.TrimSpace(name)
	if !ValidCatalogName(name) {
		return schema.Secret{}, fmt.Errorf("a valid secret name is required")
	}
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return schema.Secret{}, err
	}
	comment := "lightstar-" + name
	privatePEM := marshalOpenSSHPrivateKey(privateKey, comment)
	publicLine := marshalAuthorizedKey(publicKey, comment)
	fingerprint, err := publicKeyFingerprint(publicLine)
	if err != nil {
		return schema.Secret{}, err
	}

	s.Lock.Lock()
	defer s.Lock.Unlock()
	if err := s.ensureKeyLocked(); err != nil {
		return schema.Secret{}, err
	}
	if s.Items == nil {
		s.Items = make(map[string]*secretRecord)
	}
	if _, ok := s.Items[name]; ok {
		return schema.Secret{}, fmt.Errorf("secret %q already exists", name)
	}
	sealed, err := s.seal(privatePEM)
	if err != nil {
		return schema.Secret{}, err
	}
	id, err := NewToken()
	if err != nil {
		return schema.Secret{}, err
	}
	record := &secretRecord{
		Secret: schema.Secret{
			Id:          id[:16],
			Name:        name,
			Type:        "ssh_deploy_key",
			PublicKey:   publicLine,
			Fingerprint: fingerprint,
			CreatedAt:   time.Now().Format(time.RFC3339),
		},
		PrivateKey: sealed,
	}
	s.Items[name] = record
	if err := s.saveLocked(); err != nil {
		delete(s.Items, name)
		return schema.Secret{}, err
	}
	return record.Secret, nil
}

// ImportPublicKey stores one OpenSSH login public key without a private key.
func (s *Secrets) ImportPublicKey(name, publicKey string) (schema.Secret, error) {
	name = strings.TrimSpace(name)
	if !ValidCatalogName(name) {
		return schema.Secret{}, fmt.Errorf("a valid key name is required")
	}
	if len(publicKey) > 16384 {
		return schema.Secret{}, fmt.Errorf("public key must not exceed 16 KiB")
	}
	line, fingerprint, err := validateLoginPublicKey(publicKey)
	if err != nil {
		return schema.Secret{}, err
	}
	s.Lock.Lock()
	defer s.Lock.Unlock()
	if s.Items == nil {
		s.Items = make(map[string]*secretRecord)
	}
	if _, exists := s.Items[name]; exists {
		return schema.Secret{}, fmt.Errorf("key %q already exists", name)
	}
	id, err := NewToken()
	if err != nil {
		return schema.Secret{}, err
	}
	record := &secretRecord{Secret: schema.Secret{
		Id: id[:16], Name: name, Type: "ssh_public_key", PublicKey: line,
		Fingerprint: fingerprint, CreatedAt: time.Now().Format(time.RFC3339),
	}}
	s.Items[name] = record
	if err := s.saveLocked(); err != nil {
		delete(s.Items, name)
		return schema.Secret{}, err
	}
	return record.Secret, nil
}

// ImportDeployKey stores a deploy key copied from another node: the private
// half is re-sealed with this node's key, and the public half is checked
// against it so a mismatched pair cannot be recorded. This backs the manager's
// catalog sync; generated keys normally go through CreateDeployKey.
func (s *Secrets) ImportDeployKey(name, publicKey, privateKey string) (schema.Secret, error) {
	name = strings.TrimSpace(name)
	if !ValidCatalogName(name) {
		return schema.Secret{}, fmt.Errorf("a valid key name is required")
	}
	if len(publicKey) > 16384 {
		return schema.Secret{}, fmt.Errorf("public key must not exceed 16 KiB")
	}
	if len(privateKey) == 0 {
		return schema.Secret{}, fmt.Errorf("private key is required")
	}
	if len(privateKey) > 64<<10 {
		return schema.Secret{}, fmt.Errorf("private key must not exceed 64 KiB")
	}
	derived, err := deriveDeployPublicKey(privateKey)
	if err != nil {
		return schema.Secret{}, err
	}
	publicLine, fingerprint := "", ""
	if strings.TrimSpace(publicKey) != "" {
		publicLine, fingerprint, err = validateLoginPublicKey(publicKey)
		if err != nil {
			return schema.Secret{}, err
		}
		derivedFields := strings.Fields(derived)
		lineFields := strings.Fields(publicLine)
		if len(derivedFields) < 2 || len(lineFields) < 2 ||
			derivedFields[0] != lineFields[0] || derivedFields[1] != lineFields[1] {
			return schema.Secret{}, fmt.Errorf("public key does not match the private key")
		}
	} else {
		publicLine = derived + " lightstar-" + name
		fingerprint, err = publicKeyFingerprint(publicLine)
		if err != nil {
			return schema.Secret{}, err
		}
	}
	s.Lock.Lock()
	defer s.Lock.Unlock()
	if err := s.ensureKeyLocked(); err != nil {
		return schema.Secret{}, err
	}
	if s.Items == nil {
		s.Items = make(map[string]*secretRecord)
	}
	if _, ok := s.Items[name]; ok {
		return schema.Secret{}, fmt.Errorf("secret %q already exists", name)
	}
	sealed, err := s.seal([]byte(privateKey))
	if err != nil {
		return schema.Secret{}, err
	}
	id, err := NewToken()
	if err != nil {
		return schema.Secret{}, err
	}
	record := &secretRecord{
		Secret: schema.Secret{
			Id:          id[:16],
			Name:        name,
			Type:        "ssh_deploy_key",
			PublicKey:   publicLine,
			Fingerprint: fingerprint,
			CreatedAt:   time.Now().Format(time.RFC3339),
		},
		PrivateKey: sealed,
	}
	s.Items[name] = record
	if err := s.saveLocked(); err != nil {
		delete(s.Items, name)
		return schema.Secret{}, err
	}
	return record.Secret, nil
}

// deriveDeployPublicKey asks ssh-keygen for the public half of an OpenSSH
// private key. The private material only ever lives in a 0600 temp file that is
// removed before returning.
func deriveDeployPublicKey(privateKey string) (string, error) {
	file, err := os.CreateTemp("", "lightstar-deploy-key-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	if _, err := file.WriteString(privateKey); err != nil {
		return "", err
	}
	if err := file.Chmod(0600); err != nil {
		return "", err
	}
	if err := file.Close(); err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "ssh-keygen", "-y", "-f", file.Name()).Output()
	if err != nil {
		if _, missing := err.(*exec.Error); missing {
			return "", fmt.Errorf("ssh-keygen is required to import deploy keys")
		}
		return "", fmt.Errorf("invalid OpenSSH private key")
	}
	line := strings.TrimSpace(string(out))
	if fields := strings.Fields(line); len(fields) < 2 {
		return "", fmt.Errorf("invalid OpenSSH private key")
	}
	return line, nil
}

// Fingerprints hash the SSH wire encoding, matching ssh-keygen -l.
func publicKeyFingerprint(publicKey string) (string, error) {
	fields := strings.Fields(publicKey)
	if len(fields) < 2 {
		return "", fmt.Errorf("invalid public key")
	}
	blob, err := base64.StdEncoding.DecodeString(fields[1])
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(blob)
	return "SHA256:" + base64.RawStdEncoding.EncodeToString(sum[:]), nil
}

// OpenSSH is already required for project bootstrap. Use its parser to
// validate imported key material rather than accepting a key-shaped string.
func validateLoginPublicKey(value string) (string, string, error) {
	line := strings.TrimSpace(value)
	fields := strings.Fields(line)
	if len(fields) < 2 || strings.ContainsAny(line, "\r\n") {
		return "", "", fmt.Errorf("provide exactly one OpenSSH public key")
	}
	switch fields[0] {
	case "ssh-ed25519", "ssh-rsa", "ecdsa-sha2-nistp256", "ecdsa-sha2-nistp384", "ecdsa-sha2-nistp521",
		"sk-ssh-ed25519@openssh.com", "sk-ecdsa-sha2-nistp256@openssh.com":
	default:
		return "", "", fmt.Errorf("unsupported SSH public key type")
	}
	file, err := os.CreateTemp("", "lightstar-public-key-*.pub")
	if err != nil {
		return "", "", err
	}
	defer os.Remove(file.Name())
	if _, err := file.WriteString(line + "\n"); err != nil {
		_ = file.Close()
		return "", "", err
	}
	if err := file.Close(); err != nil {
		return "", "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := exec.CommandContext(ctx, "ssh-keygen", "-l", "-E", "sha256", "-f", file.Name()).Run(); err != nil {
		if _, missing := err.(*exec.Error); missing {
			return "", "", fmt.Errorf("ssh-keygen is required to validate public keys")
		}
		return "", "", fmt.Errorf("invalid OpenSSH public key")
	}
	fingerprint, err := publicKeyFingerprint(line)
	return line, fingerprint, err
}

// Get returns masked metadata.
func (s *Secrets) Get(name string) (schema.Secret, bool) {
	s.Lock.RLock()
	defer s.Lock.RUnlock()
	record := s.Items[strings.TrimSpace(name)]
	if record == nil {
		return schema.Secret{}, false
	}
	secret := record.Secret
	secret.Owner = schema.NormalizeOwner(secret.Owner)
	return secret, true
}

// SetOwner updates manager-visible ownership metadata for one secret.
func (s *Secrets) SetOwner(name, owner string) error {
	s.Lock.Lock()
	defer s.Lock.Unlock()
	item, ok := s.Items[name]
	if !ok || item == nil {
		return os.ErrNotExist
	}
	old := item.Owner
	item.Owner = strings.TrimSpace(owner)
	if err := s.saveLocked(); err != nil {
		item.Owner = old
		return err
	}
	return nil
}

func (s *Secrets) SetPublic(name string, public bool) error {
	s.Lock.Lock()
	defer s.Lock.Unlock()
	item, ok := s.Items[name]
	if !ok || item == nil {
		return os.ErrNotExist
	}
	old := item.Public
	item.Public = public
	if err := s.saveLocked(); err != nil {
		item.Public = old
		return err
	}
	return nil
}

// PrivateKey decrypts the deploy key PEM for a bootstrap run.
func (s *Secrets) PrivateKey(name string) (string, error) {
	s.Lock.Lock()
	defer s.Lock.Unlock()
	if err := s.ensureKeyLocked(); err != nil {
		return "", err
	}
	record := s.Items[strings.TrimSpace(name)]
	if record == nil {
		return "", fmt.Errorf("secret %q not found", name)
	}
	if record.Type != "ssh_deploy_key" || record.PrivateKey == "" {
		return "", fmt.Errorf("key %q is a login public key and cannot authenticate a git repository", name)
	}
	plain, err := s.open(record.PrivateKey)
	if err != nil {
		return "", err
	}
	return string(plain), nil
}

func (s *Secrets) List() []schema.Secret {
	s.Lock.RLock()
	defer s.Lock.RUnlock()
	out := make([]schema.Secret, 0, len(s.Items))
	for _, record := range s.Items {
		if record != nil {
			secret := record.Secret
			secret.Owner = schema.NormalizeOwner(secret.Owner)
			out = append(out, secret)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func (s *Secrets) Del(name string) (bool, error) {
	s.Lock.Lock()
	defer s.Lock.Unlock()
	record, ok := s.Items[name]
	if !ok {
		return false, nil
	}
	delete(s.Items, name)
	if err := s.saveLocked(); err != nil {
		s.Items[name] = record
		return false, err
	}
	return true, nil
}

// marshalAuthorizedKey builds an authorized_keys line for an ed25519 key.
func marshalAuthorizedKey(key ed25519.PublicKey, comment string) string {
	blob := sshString([]byte("ssh-ed25519"))
	blob = append(blob, sshString(key)...)
	line := "ssh-ed25519 " + base64.StdEncoding.EncodeToString(blob)
	if comment != "" {
		line += " " + comment
	}
	return line
}

// marshalOpenSSHPrivateKey serialises an ed25519 key in the "openssh-key-v1"
// PEM format that OpenSSH and git accept. It encrypts nothing (cipher none);
// at-rest encryption is handled by Secrets.seal.
func marshalOpenSSHPrivateKey(key ed25519.PrivateKey, comment string) []byte {
	public := key.Public().(ed25519.PublicKey)
	publicBlob := append(sshString([]byte("ssh-ed25519")), sshString(public)...)

	checkBytes := make([]byte, 4)
	_, _ = rand.Read(checkBytes)
	check := binary.BigEndian.Uint32(checkBytes)

	private := sshUint32(check)
	private = append(private, sshUint32(check)...)
	private = append(private, sshString([]byte("ssh-ed25519"))...)
	private = append(private, sshString(public)...)
	private = append(private, sshString(key)...) // 64 bytes: seed || public
	private = append(private, sshString([]byte(comment))...)
	// Pad with 1,2,3... until the block size (8 for cipher "none").
	for i := byte(1); len(private)%8 != 0; i++ {
		private = append(private, i)
	}

	body := []byte("openssh-key-v1\x00")
	body = append(body, sshString([]byte("none"))...) // cipher
	body = append(body, sshString([]byte("none"))...) // kdf
	body = append(body, sshString(nil)...)            // kdf options
	body = append(body, sshUint32(1)...)              // number of keys
	body = append(body, sshString(publicBlob)...)
	body = append(body, sshString(private)...)

	block := &pem.Block{Type: "OPENSSH PRIVATE KEY", Bytes: body}
	return pem.EncodeToMemory(block)
}

func sshString(data []byte) []byte {
	out := sshUint32(uint32(len(data)))
	return append(out, data...)
}

func sshUint32(value uint32) []byte {
	buf := make([]byte, 4)
	binary.BigEndian.PutUint32(buf, value)
	return buf
}
