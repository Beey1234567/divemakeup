package config

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

var pathLocks sync.Map // clean absolute path -> *sync.Mutex

func lockForPath(path string) *sync.Mutex {
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = filepath.Clean(path)
	}
	if existing, ok := pathLocks.Load(abs); ok {
		return existing.(*sync.Mutex)
	}
	mu := &sync.Mutex{}
	actual, _ := pathLocks.LoadOrStore(abs, mu)
	return actual.(*sync.Mutex)
}

const (
	configDirName  = "DiveMakeup"
	configFileName = "config.json"
	maxConfigBytes = 256 * 1024 // Reject oversized/corrupted config files fail-closed.
)

// LoadResult captures both the effective validated Config and whether corruption recovery occurred.
type LoadResult struct {
	Config               Config
	Path                 string
	CreatedDefault       bool
	RecoveredFromCorrupt bool
	CorruptBackupPath    string
	RecoveryReason       string
}

// Store provides atomic file persistence and fail-closed corruption recovery for Config.
type Store struct {
	path  string
	nowFn func() time.Time
}

// DefaultConfigPath resolves the OS-standard per-user config location (<UserConfigDir>/DiveMakeup/config.json).
func DefaultConfigPath() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil || strings.TrimSpace(base) == "" {
		return "", fmt.Errorf("config: resolve user config dir: %w", err)
	}
	return filepath.Join(base, configDirName, configFileName), nil
}

// NewStore creates a Store targeting path (when empty, uses DefaultConfigPath).
func NewStore(path string) (*Store, error) {
	if strings.TrimSpace(path) == "" {
		var err error
		path, err = DefaultConfigPath()
		if err != nil {
			return nil, err
		}
	}
	return &Store{
		path:  filepath.Clean(path),
		nowFn: time.Now,
	}, nil
}

// Path returns the resolved config.json path.
func (s *Store) Path() string { return s.path }

// Load reads and strictly validates config.json.
//   - If missing, returns DefaultConfig() with CreatedDefault=true without writing yet.
//   - If unreadable due to corruption, invalid/unknown fields, inline secrets, or schema violation,
//     quarantines the bad file to config.json.corrupt.<unixnano> and returns DefaultConfig() with
//     RecoveredFromCorrupt=true (never crashing startup and never echoing raw file bytes in errors).
func (s *Store) Load() (LoadResult, error) {
	mu := lockForPath(s.path)
	mu.Lock()
	defer mu.Unlock()

	res := LoadResult{
		Config: DefaultConfig(),
		Path:   s.path,
	}

	raw, origInfo, err := readBoundedFileWithInfo(s.path, maxConfigBytes)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			res.CreatedDefault = true
			return res, nil
		}
		if errors.Is(err, errConfigTooLarge) {
			return s.recoverCorruptLocked(res, origInfo, "config file exceeded size limit")
		}
		return res, fmt.Errorf("config: read file: %w", err)
	}

	cfg, parseErr := ParseStrictJSON(raw)
	if parseErr != nil {
		return s.recoverCorruptLocked(res, origInfo, parseErr.Error())
	}
	cfg, _ = MigrateDeprecatedModelIDs(cfg)
	res.Config = cfg
	return res, nil
}

// Save validates cfg, verifies serialized size fits within maxConfigBytes, and writes it
// atomically via sibling temp file (0600) + fsync + rename + best-effort directory fsync.
func (s *Store) Save(cfg Config) error {
	if err := cfg.Validate(); err != nil {
		return err
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("config: marshal: %w", err)
	}
	data = append(data, '\n')
	if len(data) > maxConfigBytes {
		return fmt.Errorf("%w: serialized config (%d bytes) exceeds %d byte limit", ErrInvalidConfig, len(data), maxConfigBytes)
	}

	mu := lockForPath(s.path)
	mu.Lock()
	defer mu.Unlock()

	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("config: create dir: %w", err)
	}

	var rnd [8]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		return fmt.Errorf("config: entropy for temp file: %w", err)
	}
	tmpPath := filepath.Join(dir, fmt.Sprintf(".%s.tmp.%s", filepath.Base(s.path), hex.EncodeToString(rnd[:])))

	f, err := os.OpenFile(tmpPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("config: open temp file: %w", err)
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return fmt.Errorf("config: write temp file: %w", err)
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return fmt.Errorf("config: sync temp file: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("config: close temp file: %w", err)
	}
	if err := os.Rename(tmpPath, s.path); err != nil {
		return fmt.Errorf("config: atomic rename: %w", err)
	}
	cleanup = false
	syncParentDir(dir)
	return nil
}

// ParseStrictJSON parses config JSON fail-closed:
//   - Rejects inline secret keys (e.g. api_key/token/secret) with ErrInlineSecretForbidden;
//   - Preserves fail-safe defaults (such as ProtectTerminals=true) if optional boolean fields are omitted,
//     while still requiring explicit schema_version == CurrentSchemaVersion;
//   - Rejects unknown fields (DisallowUnknownFields) so hidden test bypass flags cannot be injected;
//   - Rejects trailing garbage after the root JSON object;
//   - Runs full Config.Validate().
func ParseStrictJSON(raw []byte) (Config, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return Config{}, fmt.Errorf("%w: empty config json", ErrInvalidConfig)
	}

	// First scan raw keys for forbidden inline secrets so users/tools get a clear security error.
	var generic any
	if err := json.Unmarshal(raw, &generic); err != nil {
		return Config{}, fmt.Errorf("%w: malformed json syntax", ErrInvalidConfig)
	}
	if hasForbiddenSecretKey(generic) {
		return Config{}, ErrInlineSecretForbidden
	}

	// Start from safe defaults (especially ProtectTerminals=true) so omitting optional booleans
	// never silently weakens privacy, while zeroing SchemaVersion so it MUST be explicitly present.
	cfg := DefaultConfig()
	cfg.SchemaVersion = 0
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&cfg); err != nil {
		return Config{}, fmt.Errorf("%w: schema mismatch or unknown field", ErrInvalidConfig)
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return Config{}, fmt.Errorf("%w: trailing json content", ErrInvalidConfig)
	}
	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	return cfg.Clone(), nil
}

var forbiddenInlineSecretKeys = map[string]struct{}{
	"api_key":        {},
	"apikey":         {},
	"access_token":   {},
	"refresh_token":  {},
	"bearer_token":   {},
	"token":          {},
	"secret":         {},
	"client_secret":  {},
	"password":       {},
	"private_key":    {},
	"resume_handle":  {},
	"session_secret": {},
	"stt_path_token": {},
	"proxy_secret":   {},
	"secret_path":    {},
	"cli_token":      {},
}

func hasForbiddenSecretKey(v any) bool {
	switch x := v.(type) {
	case map[string]any:
		for k, val := range x {
			if _, bad := forbiddenInlineSecretKeys[strings.ToLower(strings.TrimSpace(k))]; bad {
				return true
			}
			if hasForbiddenSecretKey(val) {
				return true
			}
		}
	case []any:
		for _, item := range x {
			if hasForbiddenSecretKey(item) {
				return true
			}
		}
	}
	return false
}

var errConfigTooLarge = errors.New("config: file exceeds max size")

func readBoundedFileWithInfo(path string, maxBytes int64) ([]byte, os.FileInfo, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, nil, err
	}
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, info, err
	}
	if int64(len(data)) > maxBytes {
		return nil, info, errConfigTooLarge
	}
	return data, info, nil
}

func (s *Store) recoverCorruptLocked(res LoadResult, origInfo os.FileInfo, reason string) (LoadResult, error) {
	res.Config = DefaultConfig()
	res.RecoveredFromCorrupt = true
	res.RecoveryReason = reason

	// Re-verify file identity before quarantining so an external replacement written after read
	// is never mistakenly moved aside.
	if origInfo != nil {
		curInfo, statErr := os.Stat(s.path)
		if statErr != nil {
			if errors.Is(statErr, os.ErrNotExist) {
				return res, nil
			}
			return res, fmt.Errorf("config: stat before quarantine: %w", statErr)
		}
		if !os.SameFile(origInfo, curInfo) {
			return res, nil
		}
	}

	backup := fmt.Sprintf("%s.corrupt.%d", s.path, s.nowFn().UTC().UnixNano())
	if err := os.Rename(s.path, backup); err != nil {
		return res, fmt.Errorf("config: quarantine corrupt file: %w", err)
	}
	res.CorruptBackupPath = backup
	syncParentDir(filepath.Dir(s.path))
	return res, nil
}

// syncParentDir performs best-effort directory fsync for crash durability on Unix filesystems.
func syncParentDir(dir string) {
	d, err := os.Open(dir)
	if err != nil {
		return
	}
	_ = d.Sync()
	_ = d.Close()
}
