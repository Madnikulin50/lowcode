// Package secrets — серверное шифрование значений Secret-полей модулей.
//
// Ключи берутся из окружения процесса:
//
//	SECRET_FIELD_KEY   — base64, 32 байта (текущий ключ шифрования)
//	SECRET_FIELD_KEYS  — список через запятую, новый первым: "new,old".
//	                    Первый ключ шифрует, остальные — только расшифровка
//	                    (ротация). Перешифрование — отдельная процедура.
//
// Без ключей Secret-поля не работают: запись отказывает с ошибкой,
// чтение возвращает зашифрованное значение как есть (никакого plaintext
// fallback). Значение не предназначено для чтения человеком ни в каком виде —
// API маскирует его до попадания в клиент.
//
// Формат значения: enc1.<keyIdx>.<nonce>.<ciphertext>, всё base64url.
// AES-256-GCM, AAD — namespaceID записи (шифротекст не переносим между
// пространствами даже с тем же ключом).
package secrets

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
)

// Mask — значение, которым API закрывает секрет при обычном чтении. Также
// служит sentinel'ом «не менять» на обновлении: клиент присылает его назад,
// сервер оставляет старое значение.
const Mask = "••••••••"

// EncryptedPrefix — маркер шифрованного значения.
const EncryptedPrefix = "enc1."

var (
	ErrNoKeys       = errors.New("secrets: SECRET_FIELD_KEY (or SECRET_FIELD_KEYS) is not configured")
	ErrNotEncrypted = errors.New("secrets: value is not encrypted")
	ErrDecrypt      = errors.New("secrets: decrypt failed with all known keys")
)

var (
	mu     sync.RWMutex
	gcm    []cipher.AEAD // [0] — текущий ключ шифрования
	loaded bool
)

func keys() ([]cipher.AEAD, error) {
	mu.RLock()
	if loaded {
		defer mu.RUnlock()
		if len(gcm) == 0 {
			return nil, ErrNoKeys
		}
		out := make([]cipher.AEAD, len(gcm))
		copy(out, gcm)
		return out, nil
	}
	mu.RUnlock()

	mu.Lock()
	defer mu.Unlock()
	if loaded {
		if len(gcm) == 0 {
			return nil, ErrNoKeys
		}
		return gcm, nil
	}

	kk, err := decodeKeys(firstNonEmpty(os.Getenv("SECRET_FIELD_KEYS"), os.Getenv("SECRET_FIELD_KEY")))
	if err != nil {
		loaded = true
		return nil, err
	}
	gcm = kk
	loaded = true
	return gcm, nil
}

func decodeKeys(raw string) ([]cipher.AEAD, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, ErrNoKeys
	}
	var out []cipher.AEAD
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		rawKey, err := base64.StdEncoding.DecodeString(part)
		if err != nil {
			return nil, fmt.Errorf("secrets: decode key: %w (expecting base64, 32 bytes)", err)
		}
		if len(rawKey) != 32 {
			return nil, fmt.Errorf("secrets: key must be 32 bytes, got %d", len(rawKey))
		}
		block, err := aes.NewCipher(rawKey)
		if err != nil {
			return nil, err
		}
		a, err := cipher.NewGCM(block)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	if len(out) == 0 {
		return nil, ErrNoKeys
	}
	return out, nil
}

// SetKeysForTest подменяет ключи (тесты). nil сбрасывает состояние
// в «не сконфигурировано».
func SetKeysForTest(base64Keys []string) error {
	mu.Lock()
	defer mu.Unlock()
	gcm = nil
	loaded = false
	if base64Keys == nil {
		loaded = true
		return nil
	}
	kk, err := decodeKeys(strings.Join(base64Keys, ","))
	if err != nil {
		loaded = true
		return err
	}
	gcm = kk
	loaded = true
	return nil
}

func firstNonEmpty(vv ...string) string {
	for _, v := range vv {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// aad связывает шифротекст с пространством.
func aad(nsID uint64) []byte {
	return []byte("corteza:ns:" + strconv.FormatUint(nsID, 10))
}

// Encrypt шифрует plaintext ключом [0]. Пустые значения не шифруем —
// пусто остаётся пустым.
func Encrypt(nsID uint64, plaintext string) (string, error) {
	return encryptWithAAD(aad(nsID), plaintext)
}

// VaultAAD связывает шифротекст системного хранилища секретов с элементом
// vault: шифротекст не переносим между элементами даже с тем же ключом.
func VaultAAD(itemID uint64) []byte {
	return []byte("corteza:vault:" + strconv.FormatUint(itemID, 10))
}

// EncryptVault шифрует значение элемента хранилища (AAD — itemID).
func EncryptVault(itemID uint64, plaintext string) (string, error) {
	return encryptWithAAD(VaultAAD(itemID), plaintext)
}

// DecryptVault расшифровывает значение элемента хранилища.
func DecryptVault(itemID uint64, value string) (string, error) {
	return decryptWithAAD(VaultAAD(itemID), value)
}

// LlmServerAAD связывает шифротекст токена LLM-сервера с конкретной записью
// реестра: токен нельзя перенести на другой сервер даже с тем же ключом.
func LlmServerAAD(serverID uint64) []byte {
	return []byte("corteza:llm-server:" + strconv.FormatUint(serverID, 10))
}

// EncryptLlmServer шифрует токен доступа к LLM-серверу (AAD — serverID).
func EncryptLlmServer(serverID uint64, plaintext string) (string, error) {
	return encryptWithAAD(LlmServerAAD(serverID), plaintext)
}

// DecryptLlmServer расшифровывает токен доступа к LLM-серверу.
func DecryptLlmServer(serverID uint64, value string) (string, error) {
	return decryptWithAAD(LlmServerAAD(serverID), value)
}

func encryptWithAAD(aadValue []byte, plaintext string) (string, error) {
	if plaintext == "" {
		return "", nil
	}
	kk, err := keys()
	if err != nil {
		return "", err
	}
	nonce := make([]byte, kk[0].NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	ct := kk[0].Seal(nil, nonce, []byte(plaintext), aadValue)
	return strings.Join([]string{
		EncryptedPrefix[:len(EncryptedPrefix)-1],
		"0",
		base64.RawURLEncoding.EncodeToString(nonce),
		base64.RawURLEncoding.EncodeToString(ct),
	}, "."), nil
}

// IsEncrypted — true если значение выглядит как наш шифротекст.
func IsEncrypted(v string) bool {
	return strings.HasPrefix(v, EncryptedPrefix)
}

// Decrypt расшифровывает значение любым известным ключом. Нешифрованное
// значение возвращает ErrNotEncrypted — вызывающий решает, что с ним делать
// (миграция принимает его как есть).
func Decrypt(nsID uint64, value string) (string, error) {
	return decryptWithAAD(aad(nsID), value)
}

func decryptWithAAD(aadValue []byte, value string) (string, error) {
	parts := strings.Split(value, ".")
	if len(parts) != 4 || parts[0] != "enc1" {
		return "", ErrNotEncrypted
	}
	kk, err := keys()
	if err != nil {
		return "", err
	}
	keyIdx, err := strconv.Atoi(parts[1])
	if err != nil || keyIdx < 0 || keyIdx >= len(kk) {
		keyIdx = 0 // значение от другого набора ключей — пробуем все
	}
	nonce, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return "", fmt.Errorf("secrets: bad nonce: %w", err)
	}
	ct, err := base64.RawURLEncoding.DecodeString(parts[3])
	if err != nil {
		return "", fmt.Errorf("secrets: bad ciphertext: %w", err)
	}
	try := func(k cipher.AEAD) ([]byte, error) { return k.Open(nil, nonce, ct, aadValue) }
	if keyIdx < len(kk) {
		if pt, err := try(kk[keyIdx]); err == nil {
			return string(pt), nil
		}
	}
	for i, k := range kk {
		if i == keyIdx {
			continue
		}
		if pt, err := try(k); err == nil {
			return string(pt), nil
		}
	}
	return "", ErrDecrypt
}
