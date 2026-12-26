// Package voice 管理内置音色元数据与克隆音色的文件存储（不落数据库）。
// 克隆音色保存在 <DataDir>/voices/<owner>/<name>.mtv，旁边 <name>.json 存元数据。
package voice

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	KindBuiltin = "builtin"
	KindCloned  = "cloned"
	LocalOwner  = "local" // CLI 克隆音色使用的 owner
)

var nameRe = regexp.MustCompile(`^[\p{L}\p{N}_-]{2,20}$`)

// Builtin 是内置音色条目（来自 voices.json）。
type Builtin struct {
	Name       string `json:"-"`
	Language   string `json:"language"`
	Transcript string `json:"transcript"`
}

// Cloned 是克隆音色元数据（sidecar json）。
type Cloned struct {
	Name       string `json:"name"`
	Language   string `json:"language"`
	Transcript string `json:"transcript"`
	OwnerID    string `json:"owner_id"`
	CreatedAt  string `json:"created_at"`
	Kind       string `json:"kind"`
}

// Store 负责读取/保存音色文件。
type Store struct {
	BuiltinDir string // 内置音色目录（*.mtv + voices.json）
	DataDir    string // 数据目录（克隆音色在 <DataDir>/voices/<owner>/）
}

func NewStore(builtinDir, dataDir string) *Store {
	return &Store{BuiltinDir: builtinDir, DataDir: dataDir}
}

// BuiltinMap 读取内置音色元数据。
func (s *Store) BuiltinMap() (map[string]Builtin, error) {
	raw, err := os.ReadFile(filepath.Join(s.BuiltinDir, "voices.json"))
	if err != nil {
		return nil, err
	}
	var m map[string]Builtin
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, err
	}
	for name := range m {
		b := m[name]
		b.Name = name
		m[name] = b
	}
	return m, nil
}

// BuiltinList 返回按名称排序的内置音色。
func (s *Store) BuiltinList() ([]Builtin, error) {
	m, err := s.BuiltinMap()
	if err != nil {
		return nil, err
	}
	out := make([]Builtin, 0, len(m))
	for _, b := range m {
		out = append(out, b)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// BuiltinAudioPath 返回内置音色 .mtv 路径。
func (s *Store) BuiltinAudioPath(name string) string {
	return filepath.Join(s.BuiltinDir, name+".mtv")
}

// ValidateName 校验音色名：2~20 字符，字母/数字/下划线/连字符（支持中文等 Unicode 字母）。
func ValidateName(name string) error {
	if !nameRe.MatchString(name) || utf8.RuneCountInString(name) > 20 {
		return errors.New("音色名需为 2~20 个字符，仅允许字母、数字、中文、下划线和连字符")
	}
	return nil
}

func (s *Store) ownerDir(ownerID string) string {
	if ownerID == "" {
		ownerID = LocalOwner
	}
	return filepath.Join(s.DataDir, "voices", ownerID)
}

// AudioPath 返回克隆音色 .mtv 路径。
func (s *Store) AudioPath(ownerID, name string) string {
	return filepath.Join(s.ownerDir(ownerID), name+".mtv")
}

// MetaPath 返回克隆音色 sidecar .json 路径。
func (s *Store) MetaPath(ownerID, name string) string {
	return filepath.Join(s.ownerDir(ownerID), name+".json")
}

// SaveCloned 写入克隆音色 sidecar（mtv 已由调用方写好）。
func (s *Store) SaveCloned(c Cloned) error {
	if err := ValidateName(c.Name); err != nil {
		return err
	}
	if c.OwnerID == "" {
		c.OwnerID = LocalOwner
	}
	if c.Kind == "" {
		c.Kind = KindCloned
	}
	if c.CreatedAt == "" {
		c.CreatedAt = time.Now().UTC().Format(time.RFC3339)
	}
	if err := os.MkdirAll(s.ownerDir(c.OwnerID), 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(s.MetaPath(c.OwnerID, c.Name), raw, 0o644)
}

// GetCloned 读取指定 owner 的克隆音色元数据；不存在返回 (nil, nil)。
func (s *Store) GetCloned(ownerID, name string) (*Cloned, error) {
	if ValidateName(name) != nil {
		return nil, nil
	}
	raw, err := os.ReadFile(s.MetaPath(ownerID, name))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var c Cloned
	if err := json.Unmarshal(raw, &c); err != nil {
		return nil, fmt.Errorf("音色元数据损坏 %s: %w", name, err)
	}
	return &c, nil
}

// ListCloned 列出克隆音色；ownerID 为空时递归扫描所有 owner。
func (s *Store) ListCloned(ownerID string) ([]Cloned, error) {
	var out []Cloned
	if ownerID != "" {
		dir := s.ownerDir(ownerID)
		entries, err := os.ReadDir(dir)
		if err != nil {
			if os.IsNotExist(err) {
				return nil, nil
			}
			return nil, err
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
				continue
			}
			c, err := s.GetCloned(ownerID, strings.TrimSuffix(e.Name(), ".json"))
			if err == nil && c != nil {
				out = append(out, *c)
			}
		}
	} else {
		root := filepath.Join(s.DataDir, "voices")
		owners, err := os.ReadDir(root)
		if err != nil {
			if os.IsNotExist(err) {
				return nil, nil
			}
			return nil, err
		}
		for _, o := range owners {
			if !o.IsDir() {
				continue
			}
			items, _ := s.ListCloned(o.Name())
			out = append(out, items...)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt < out[j].CreatedAt })
	return out, nil
}
