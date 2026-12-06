package service

import (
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
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/danieldin95/lightstar/pkg/schema"
)

// secretRecord is the persisted form: the private key is AES-GCM encrypted.
type secretRecord struct {
	schema.Secret
	PrivateKey string `json:"privateKey"` // base64(nonce || ciphertext)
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
	sum := sha256.Sum256(publicKey)
	fingerprint := "SHA256:" + base64.RawStdEncoding.EncodeToString(sum[:])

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

// Get returns masked metadata.
func (s *Secrets) Get(name string) (schema.Secret, bool) {
	s.Lock.RLock()
	defer s.Lock.RUnlock()
	record := s.Items[strings.TrimSpace(name)]
	if record == nil {
		return schema.Secret{}, false
	}
	return record.Secret, true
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
			out = append(out, record.Secret)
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
