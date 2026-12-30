package settings

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"log/slog"
	"maps"
	"sort"
	"strconv"
	"strings"
	"sync"

	"litepan/internal/domain"
)

const sensitiveMask = "******"

// Service 在内存持有 DB 覆盖值快照，读取走内存加代码默认值，避免每次列目录都查库。
type Service struct {
	specs []Spec
	byKey map[string]*Spec
	cats  []Category

	repo        domain.ConfigRepository
	log         *slog.Logger
	strmTokenMu sync.Mutex
	mu          sync.RWMutex
	vals        map[string]string // 仅 DB 中存在的覆盖值
}

type configBatchWriter interface {
	SetMany(ctx context.Context, values map[string]string) error
}

// SetLogger 装配期注入 config 模块 logger；不调用则不记录变更日志。
func (s *Service) SetLogger(log *slog.Logger) {
	s.log = log
}

// Reload 在其它入口直接写配置仓储后刷新内存快照。
func (s *Service) Reload(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	all, err := s.repo.All(ctx)
	if err != nil {
		return err
	}
	if split := splitProxyCredentials(all); split != nil {
		if err := s.persist(ctx, split); err != nil {
			return err
		}
		maps.Copy(all, split)
	}
	s.vals = all
	return nil
}

// New 构造服务并加载一次 DB 覆盖值。
func New(ctx context.Context, repo domain.ConfigRepository) (*Service, error) {
	specs := defaultSpecs()
	byKey := make(map[string]*Spec, len(specs))
	for i := range specs {
		byKey[specs[i].Key] = &specs[i]
	}
	s := &Service{specs: specs, byKey: byKey, cats: categories(), repo: repo}
	if err := s.Reload(ctx); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Service) raw(key string) (string, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	v, ok := s.vals[key]
	return v, ok
}

// String 返回字符串设置，缺失/空回落默认，并应用 normalize（如有）。
func (s *Service) String(key string) string {
	sp := s.byKey[key]
	if sp == nil {
		return ""
	}
	v, ok := s.raw(key)
	if !ok || strings.TrimSpace(v) == "" {
		v = sp.Default
	}
	if sp.normalize != nil {
		return sp.normalize(v)
	}
	return v
}

// StringAllowEmpty 读取字符串设置时保留显式写入的空值；仅当该键从未存储时使用默认值。
func (s *Service) StringAllowEmpty(key string) string {
	sp := s.byKey[key]
	if sp == nil {
		return ""
	}
	v, ok := s.raw(key)
	if !ok {
		v = sp.Default
	}
	if sp.normalize != nil {
		return sp.normalize(v)
	}
	return v
}

// Int 返回整型设置，缺失/非法回落默认，并按 Min/Max 收口。
func (s *Service) Int(key string) int {
	sp := s.byKey[key]
	if sp == nil {
		return 0
	}
	n, err := strconv.Atoi(strings.TrimSpace(s.rawOrDefault(key, sp)))
	if err != nil {
		n, _ = strconv.Atoi(sp.Default)
	}
	if sp.Min != nil && n < *sp.Min {
		n = *sp.Min
	}
	if sp.Max != nil && n > *sp.Max {
		n = *sp.Max
	}
	return n
}

// Bool 返回布尔设置，缺失回落默认。
func (s *Service) Bool(key string) bool {
	sp := s.byKey[key]
	if sp == nil {
		return false
	}
	return parseBool(s.rawOrDefault(key, sp))
}

func (s *Service) rawOrDefault(key string, sp *Spec) string {
	if v, ok := s.raw(key); ok && strings.TrimSpace(v) != "" {
		return v
	}
	return sp.Default
}

// Item 是面向后台的设置项：元数据 + 当前值 + 是否默认。
type Item struct {
	Key         string   `json:"key"`
	Type        Type     `json:"type"`
	Category    string   `json:"category"`
	Label       string   `json:"label"`
	Description string   `json:"description,omitempty"`
	Value       string   `json:"value"`
	Default     string   `json:"default"`
	IsDefault   bool     `json:"is_default"`
	Unit        string   `json:"unit,omitempty"`
	Min         *int     `json:"min,omitempty"`
	Max         *int     `json:"max,omitempty"`
	Options     []Option `json:"options,omitempty"`
	Sensitive   bool     `json:"sensitive,omitempty"`
}

// Payload 是 GET /admin/settings 的返回体：分组 + 设置项。
type Payload struct {
	Categories []Category `json:"categories"`
	Items      []Item     `json:"items"`
}

// Snapshot 返回当前全部设置（含元数据与当前值），按声明顺序；不含 Hidden 键。
func (s *Service) Snapshot() Payload {
	return s.snapshot(false)
}

// SnapshotAll 同 Snapshot，但额外带上 Hidden 键（敏感值仍打码）。
// 供界面偏好这类"后台不展示、前端需要读回"的设置使用。
func (s *Service) SnapshotAll() Payload {
	return s.snapshot(true)
}

func (s *Service) snapshot(includeHidden bool) Payload {
	items := make([]Item, 0, len(s.specs))
	for i := range s.specs {
		sp := &s.specs[i]
		if sp.Hidden && !includeHidden {
			continue
		}
		stored, ok := s.raw(sp.Key)
		value := sp.Default
		isDefault := true
		if ok && strings.TrimSpace(stored) != "" {
			value = sp.canonical(stored)
			isDefault = value == sp.Default
		}
		if sp.Sensitive && value != "" {
			value = sensitiveMask
		}
		items = append(items, Item{
			Key:         sp.Key,
			Type:        sp.Type,
			Category:    sp.Category,
			Label:       sp.Label,
			Description: sp.Description,
			Value:       value,
			Default:     sp.Default,
			IsDefault:   isDefault,
			Unit:        sp.Unit,
			Min:         sp.Min,
			Max:         sp.Max,
			Options:     sp.Options,
			Sensitive:   sp.Sensitive,
		})
	}
	return Payload{Categories: s.cats, Items: items}
}

// Update 校验并写入一批设置（只接受已知键），成功后增量更新内存快照。
func (s *Service) Update(ctx context.Context, in map[string]string) error {
	return s.update(ctx, in, true)
}

// UpdateSilent 校验并写入内部状态，但不产生“系统设置已更新”日志。
// 仅用于公告已读版本等非用户设置，普通设置更新仍应调用 Update。
func (s *Service) UpdateSilent(ctx context.Context, in map[string]string) error {
	return s.update(ctx, in, false)
}

func (s *Service) update(ctx context.Context, in map[string]string, writeLog bool) error {
	normalized := make(map[string]string, len(in))
	for k, v := range in {
		sp := s.byKey[k]
		if sp == nil {
			return domain.Errorf(domain.CodeValidation, "未知设置项：%s", k)
		}
		val, err := sp.validate(v)
		if err != nil {
			return err
		}
		if sp.Sensitive && val == sensitiveMask {
			continue
		}
		normalized[k] = val
	}
	if address, changed := normalized[KeyGlobalProxyURL]; changed {
		if _, supplied := normalized[KeyGlobalProxyPassword]; !supplied {
			if _, err := s.SavedProxyPassword(address); err != nil {
				return err
			}
		}
	}
	writes := maps.Clone(normalized)
	if next, ok := normalized[KeyStrmToken]; ok {
		s.strmTokenMu.Lock()
		defer s.strmTokenMu.Unlock()
		if old := s.String(KeyStrmToken); old != "" && old != next {
			s.addRetiredStrmToken(writes, old)
		}
	}
	if err := s.persist(ctx, writes); err != nil {
		return err
	}
	s.mu.Lock()
	maps.Copy(s.vals, writes)
	s.mu.Unlock()
	// 全部为 SilentLog 键（例如信息条开合这类界面偏好）时不写日志，避免噪音。
	if writeLog && len(normalized) > 0 {
		allSilent := true
		for k := range normalized {
			if sp := s.byKey[k]; sp == nil || !sp.SilentLog {
				allSilent = false
				break
			}
		}
		if allSilent {
			writeLog = false
		}
	}
	if writeLog && s.log != nil && len(normalized) > 0 {
		keys := make([]string, 0, len(normalized))
		for k := range normalized {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		s.log.Info("系统设置已更新", "keys", strings.Join(keys, ", "), "count", len(keys))
	}
	return nil
}

func (s *Service) persist(ctx context.Context, values map[string]string) error {
	if len(values) == 0 {
		return nil
	}
	if writer, ok := s.repo.(configBatchWriter); ok {
		return writer.SetMany(ctx, values)
	}
	for k, v := range values {
		if err := s.repo.Set(ctx, k, v); err != nil {
			return err
		}
	}
	return nil
}

// 旧 Key 只存摘要，用于判断 STRM 归属。
const strmRetiredTokenHashes = "strm_retired_token_hashes"

func (s *Service) IsRetiredStrmToken(token string) bool {
	if s == nil || token == "" {
		return false
	}
	hashes, _ := s.raw(strmRetiredTokenHashes)
	return strings.Contains(" "+hashes+" ", " "+strmTokenDigest(token)+" ")
}

func (s *Service) addRetiredStrmToken(writes map[string]string, token string) {
	hashes, _ := s.raw(strmRetiredTokenHashes)
	digest := strmTokenDigest(token)
	if strings.Contains(" "+hashes+" ", " "+digest+" ") {
		return
	}
	hashes = strings.TrimSpace(hashes + " " + digest)
	writes[strmRetiredTokenHashes] = hashes
}

func strmTokenDigest(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// canonical 把存储值规范化为对外展示形式（应用 normalize / 收口范围）。
func (sp *Spec) canonical(stored string) string {
	switch sp.Type {
	case TypeString, TypeSelect:
		if sp.normalize != nil {
			return sp.normalize(stored)
		}
		return strings.TrimSpace(stored)
	case TypeInt:
		n, err := strconv.Atoi(strings.TrimSpace(stored))
		if err != nil {
			return sp.Default
		}
		if sp.Min != nil && n < *sp.Min {
			n = *sp.Min
		}
		if sp.Max != nil && n > *sp.Max {
			n = *sp.Max
		}
		return strconv.Itoa(n)
	case TypeBool:
		return strconv.FormatBool(parseBool(stored))
	default:
		return strings.TrimSpace(stored)
	}
}

// validate 校验单个写入值并返回规范化后的存储字符串。
func (sp *Spec) validate(raw string) (string, error) {
	v := strings.TrimSpace(raw)
	if sp.check != nil {
		if err := sp.check(v); err != nil {
			return "", domain.Errorf(domain.CodeValidation, "%v", err)
		}
	}
	switch sp.Type {
	case TypeString:
		if sp.normalize != nil {
			return sp.normalize(v), nil
		}
		return v, nil
	case TypeInt:
		n, err := strconv.Atoi(v)
		if err != nil {
			return "", domain.Errorf(domain.CodeValidation, "%s 需为整数", sp.Label)
		}
		if sp.Min != nil && n < *sp.Min {
			return "", domain.Errorf(domain.CodeValidation, "%s 不能小于 %d", sp.Label, *sp.Min)
		}
		if sp.Max != nil && n > *sp.Max {
			return "", domain.Errorf(domain.CodeValidation, "%s 不能大于 %d", sp.Label, *sp.Max)
		}
		return strconv.Itoa(n), nil
	case TypeBool:
		return strconv.FormatBool(parseBool(v)), nil
	case TypeSelect:
		for _, o := range sp.Options {
			if o.Value == v {
				return v, nil
			}
		}
		return "", domain.Errorf(domain.CodeValidation, "%s 取值非法", sp.Label)
	default:
		return v, nil
	}
}

func parseBool(s string) bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "true", "1", "yes", "on":
		return true
	default:
		return false
	}
}
