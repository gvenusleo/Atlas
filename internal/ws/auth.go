package ws

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	devicesFile          = "remote-devices.json"
	pairingScheme        = "atlas-pair"
	pairingHost          = "v1"
	defaultPairingTTL    = 5 * time.Minute
	maxPairBodyBytes     = 4096
	maxPairingFailures   = 10
	maxMetaNameRunes     = 48
	maxMetaFieldRunes    = 64
	metaPersistMinDelay  = 10 * time.Second
	lastSeenPersistDelay = 5 * time.Minute
)

// DeviceInfo 描述远程客户端上报的设备名称、平台、机型、系统版本与应用版本。
type DeviceInfo struct {
	Name       string `json:"name,omitempty"`
	Platform   string `json:"platform,omitempty"`
	Model      string `json:"model,omitempty"`
	OSVersion  string `json:"osVersion,omitempty"`
	AppVersion string `json:"appVersion,omitempty"`
}

func (d DeviceInfo) empty() bool {
	return d.Name == "" && d.Platform == "" && d.Model == "" &&
		d.OSVersion == "" && d.AppVersion == ""
}

func normalizeDeviceInfo(info DeviceInfo, fallbackName string) DeviceInfo {
	out := DeviceInfo{
		Name:       sanitizeMetaField(info.Name, maxMetaNameRunes),
		Platform:   sanitizeMetaField(info.Platform, maxMetaFieldRunes),
		Model:      sanitizeMetaField(info.Model, maxMetaFieldRunes),
		OSVersion:  sanitizeMetaField(info.OSVersion, maxMetaFieldRunes),
		AppVersion: sanitizeMetaField(info.AppVersion, maxMetaFieldRunes),
	}
	if out.Name == "" {
		out.Name = sanitizeMetaField(fallbackName, maxMetaNameRunes)
	}
	if out.Name == "" {
		out.Name = sanitizeMetaField(out.Model, maxMetaNameRunes)
	}
	return out
}

func isGenericDeviceName(name string) bool {
	switch strings.TrimSpace(name) {
	case "", "移动设备", "Android 设备", "iPhone / iPad":
		return true
	default:
		return false
	}
}

// PairedDevice 记录桌面端已授权的远程设备，磁盘上仅保存令牌 SHA-256 哈希。
type PairedDevice struct {
	ID         string    `json:"id"`
	Name       string    `json:"name"`
	CustomName bool      `json:"customName,omitzero"`
	Platform   string    `json:"platform,omitempty"`
	Model      string    `json:"model,omitempty"`
	OSVersion  string    `json:"osVersion,omitempty"`
	AppVersion string    `json:"appVersion,omitempty"`
	LastIP     string    `json:"lastIP,omitempty"`
	TokenHash  string    `json:"tokenHash"`
	CreatedAt  time.Time `json:"createdAt"`
	LastSeenAt time.Time `json:"lastSeenAt,omitzero"`
}

// PairingCode 表示桌面端当前有效的一次性配对码及过期时间。
type PairingCode struct {
	Code      string
	ExpiresAt time.Time
}

// PairingPayload 是从二维码或配对串解析出的配对参数。
type PairingPayload struct {
	URL         string
	Fingerprint string
	Code        string
}

type pairRequest struct {
	Code       string      `json:"code"`
	DeviceName string      `json:"deviceName,omitempty"`
	Device     *DeviceInfo `json:"device,omitempty"`
}

// PairResponse 是桌面端验证一次性配对码后返回给移动端的长期设备凭据与服务端名称。
type PairResponse struct {
	DeviceID   string `json:"deviceId"`
	Token      string `json:"token"`
	ServerName string `json:"serverName,omitempty"`
}

type persistedDevices struct {
	Devices []PairedDevice `json:"devices"`
}

// AuthStore 管理桌面端已配对设备与一次性配对码，负责持久化与常量时间令牌校验。
type AuthStore struct {
	path string

	mu           sync.Mutex
	devices      []PairedDevice
	lastPersist  map[string]time.Time
	pairing      *PairingCode
	pairFailures int
	expireTimer  *time.Timer
	listeners    map[int]func()
	nextSub      int
}

// OpenAuthStore 打开或初始化位于 dir/remote-devices.json 的设备授权存储。
// 文件内容损坏时改名备份并以空设备表启动，避免远程访问配置损坏阻断桌面端主程序。
func OpenAuthStore(dir string) (*AuthStore, error) {
	if strings.TrimSpace(dir) == "" {
		return nil, errors.New("授权存储目录不能为空")
	}
	s := &AuthStore{
		path:        filepath.Join(dir, devicesFile),
		lastPersist: make(map[string]time.Time),
		listeners:   make(map[int]func()),
	}
	data, err := os.ReadFile(s.path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return s, nil
		}
		return nil, fmt.Errorf("读取已配对设备列表失败：%w", err)
	}
	var saved persistedDevices
	if err := json.Unmarshal(data, &saved); err != nil {
		backup := fmt.Sprintf("%s.corrupt-%d", s.path, time.Now().UnixNano())
		if rerr := os.Rename(s.path, backup); rerr != nil {
			log.Printf("已配对设备文件损坏且备份失败: %v（原错误: %v）", rerr, err)
		} else {
			log.Printf("已配对设备文件损坏，已备份至 %s 并重置为空列表", backup)
		}
		return s, nil
	}
	s.devices = saved.Devices
	return s, nil
}

// OnChange 订阅已配对设备列表或配对码变化，返回取消订阅函数。
func (s *AuthStore) OnChange(fn func()) func() {
	s.mu.Lock()
	s.nextSub++
	id := s.nextSub
	s.listeners[id] = fn
	s.mu.Unlock()
	return func() {
		s.mu.Lock()
		delete(s.listeners, id)
		s.mu.Unlock()
	}
}

func (s *AuthStore) emitChange() {
	s.mu.Lock()
	fns := slices.Collect(maps.Values(s.listeners))
	s.mu.Unlock()
	for _, fn := range fns {
		fn()
	}
}

// CreatePairing 生成一条新的一次性配对码并替换旧配对码，到期时自动通知订阅者收起过期二维码。
func (s *AuthStore) CreatePairing(ttl time.Duration) (PairingCode, error) {
	ttl = cmp.Or(ttl, defaultPairingTTL)
	code, err := randomHex(16)
	if err != nil {
		return PairingCode{}, err
	}
	p := PairingCode{Code: code, ExpiresAt: time.Now().Add(ttl)}
	s.mu.Lock()
	if s.expireTimer != nil {
		s.expireTimer.Stop()
		s.expireTimer = nil
	}
	s.pairing = &p
	s.pairFailures = 0
	if ttl > 0 {
		s.expireTimer = time.AfterFunc(ttl, func() { s.expirePairing(code) })
	}
	s.mu.Unlock()
	s.emitChange()
	return p, nil
}

func (s *AuthStore) expirePairing(code string) {
	s.mu.Lock()
	expired := s.pairing != nil && s.pairing.Code == code
	if expired {
		s.pairing = nil
		s.pairFailures = 0
		s.expireTimer = nil
	}
	s.mu.Unlock()
	if expired {
		s.emitChange()
	}
}

// ActivePairing 返回尚未过期的当前配对码。
func (s *AuthStore) ActivePairing() (PairingCode, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pairing == nil || time.Now().After(s.pairing.ExpiresAt) {
		return PairingCode{}, false
	}
	return *s.pairing, true
}

// CancelPairing 作废当前尚未使用的配对码。
func (s *AuthStore) CancelPairing() {
	s.mu.Lock()
	had := s.pairing != nil
	s.pairing = nil
	s.pairFailures = 0
	if s.expireTimer != nil {
		s.expireTimer.Stop()
		s.expireTimer = nil
	}
	s.mu.Unlock()
	if had {
		s.emitChange()
	}
}

// ExchangePairing 校验并一次性消费配对码，签发 256 位随机 Bearer 令牌并落盘设备哈希。
func (s *AuthStore) ExchangePairing(code, deviceName string) (PairedDevice, string, error) {
	return s.ExchangePairingInfo(code, DeviceInfo{Name: deviceName}, "")
}

// ExchangePairingInfo 校验并一次性消费配对码，保存完整设备元数据与来源 IP。
// 连续校验失败达到上限时立即作废当前配对码，防止局域网暴力尝试。
func (s *AuthStore) ExchangePairingInfo(
	code string, info DeviceInfo, remoteIP string,
) (PairedDevice, string, error) {
	code = strings.TrimSpace(code)
	if code == "" {
		return PairedDevice{}, "", ErrUnauthorized
	}
	deviceID, err := randomHex(12)
	if err != nil {
		return PairedDevice{}, "", err
	}
	token, err := randomHex(32)
	if err != nil {
		return PairedDevice{}, "", err
	}
	norm := normalizeDeviceInfo(info, "")
	now := time.Now().UTC()
	dev := PairedDevice{
		ID:         deviceID,
		Name:       cmp.Or(norm.Name, "移动设备"),
		Platform:   norm.Platform,
		Model:      norm.Model,
		OSVersion:  norm.OSVersion,
		AppVersion: norm.AppVersion,
		LastIP:     sanitizeMetaField(remoteIP, maxMetaFieldRunes),
		TokenHash:  hashToken(token),
		CreatedAt:  now,
	}

	s.mu.Lock()
	invalidated, err := s.consumePairingLocked(code)
	if err != nil {
		s.mu.Unlock()
		if invalidated {
			s.emitChange()
		}
		return PairedDevice{}, "", err
	}
	s.devices = append(s.devices, dev)
	if err := s.saveLocked(); err != nil {
		s.devices = s.devices[:len(s.devices)-1]
		s.mu.Unlock()
		return PairedDevice{}, "", err
	}
	s.lastPersist[deviceID] = now
	s.mu.Unlock()
	s.emitChange()
	return dev, token, nil
}

func (s *AuthStore) consumePairingLocked(code string) (invalidated bool, err error) {
	if s.pairing == nil || time.Now().After(s.pairing.ExpiresAt) {
		return false, ErrUnauthorized
	}
	if subtle.ConstantTimeCompare([]byte(s.pairing.Code), []byte(code)) != 1 {
		s.pairFailures++
		if s.pairFailures >= maxPairingFailures {
			s.clearPairingLocked()
			return true, ErrUnauthorized
		}
		return false, ErrUnauthorized
	}
	// 校验通过即刻消费，防止并发或重放使用同一配对码。
	s.clearPairingLocked()
	return false, nil
}

func (s *AuthStore) clearPairingLocked() {
	s.pairing = nil
	s.pairFailures = 0
	if s.expireTimer != nil {
		s.expireTimer.Stop()
		s.expireTimer = nil
	}
}

// Device 返回指定设备的最新持久化快照。
func (s *AuthStore) Device(deviceID string) (PairedDevice, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := slices.IndexFunc(s.devices, func(d PairedDevice) bool { return d.ID == deviceID })
	if idx < 0 {
		return PairedDevice{}, false
	}
	return s.devices[idx], true
}

// Rename 修改已配对设备的显示名称并标记为自定义名称，避免后续重连被自动识别名覆盖。
func (s *AuthStore) Rename(deviceID, name string) error {
	clean := sanitizeMetaField(name, maxMetaNameRunes)
	if clean == "" {
		return errors.New("设备名称不能为空")
	}
	s.mu.Lock()
	idx := slices.IndexFunc(s.devices, func(d PairedDevice) bool { return d.ID == deviceID })
	if idx < 0 {
		s.mu.Unlock()
		return errors.New("设备不存在或已被撤销")
	}
	prev := s.devices[idx]
	if prev.Name == clean && prev.CustomName {
		s.mu.Unlock()
		return nil
	}
	s.devices[idx].Name = clean
	s.devices[idx].CustomName = true
	if err := s.saveLocked(); err != nil {
		s.devices[idx] = prev
		s.mu.Unlock()
		return err
	}
	s.lastPersist[deviceID] = time.Now().UTC()
	s.mu.Unlock()
	s.emitChange()
	return nil
}

// RecordConnection 在设备通过 WebSocket 握手后同步其最新元数据、来源 IP 与活跃时间。
// 首次补全空元数据立即落盘，已存在字段高频变动按最小间隔节流，写盘失败回滚内存变更。
func (s *AuthStore) RecordConnection(deviceID string, info DeviceInfo, remoteIP string) {
	if deviceID == "" {
		return
	}
	norm := normalizeDeviceInfo(info, "")
	ip := sanitizeMetaField(remoteIP, maxMetaFieldRunes)
	now := time.Now().UTC()

	s.mu.Lock()
	idx := slices.IndexFunc(s.devices, func(d PairedDevice) bool { return d.ID == deviceID })
	if idx < 0 {
		s.mu.Unlock()
		return
	}
	prev := s.devices[idx]
	next := prev
	metaChanged, filledEmpty := mergeDeviceMeta(&next, norm, ip)
	next.LastSeenAt = now

	sincePersist := now.Sub(s.lastPersist[deviceID])
	canPersistMeta := metaChanged && (filledEmpty || sincePersist >= metaPersistMinDelay)
	shouldPersist := canPersistMeta || sincePersist >= lastSeenPersistDelay
	if shouldPersist {
		s.devices[idx] = next
		if err := s.saveLocked(); err != nil {
			// 写盘失败时回滚元数据，仅保留内存态活跃时间，避免内存与磁盘分裂。
			prev.LastSeenAt = now
			s.devices[idx] = prev
			s.mu.Unlock()
			return
		}
		s.lastPersist[deviceID] = now
		s.mu.Unlock()
		if metaChanged {
			s.emitChange()
		}
		return
	}
	s.devices[idx].LastSeenAt = now
	s.mu.Unlock()
}

func mergeDeviceMeta(dev *PairedDevice, norm DeviceInfo, ip string) (changed, filledEmpty bool) {
	setIf := func(dst *string, val string) {
		if val == "" || *dst == val {
			return
		}
		if *dst == "" {
			filledEmpty = true
		}
		*dst = val
		changed = true
	}
	setIf(&dev.Platform, norm.Platform)
	setIf(&dev.Model, norm.Model)
	setIf(&dev.OSVersion, norm.OSVersion)
	setIf(&dev.AppVersion, norm.AppVersion)
	setIf(&dev.LastIP, ip)
	if !dev.CustomName && norm.Name != "" && !isGenericDeviceName(norm.Name) &&
		dev.Name != norm.Name {
		if isGenericDeviceName(dev.Name) {
			filledEmpty = true
		}
		dev.Name = norm.Name
		changed = true
	}
	return changed, filledEmpty
}

// TouchLastSeen 在设备断连时刷新内存中的最近活跃时间，便于离线展示。
func (s *AuthStore) TouchLastSeen(deviceID string) {
	if deviceID == "" {
		return
	}
	s.mu.Lock()
	idx := slices.IndexFunc(s.devices, func(d PairedDevice) bool { return d.ID == deviceID })
	if idx >= 0 {
		s.devices[idx].LastSeenAt = time.Now().UTC()
	}
	s.mu.Unlock()
}

// HasDevice 报告指定设备当前是否仍在已授权列表中，用于握手注册后防范与撤销并发的 TOCTOU。
func (s *AuthStore) HasDevice(deviceID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.ContainsFunc(s.devices, func(d PairedDevice) bool { return d.ID == deviceID })
}

// Authenticate 验证 HTTP 请求头中的 Authorization: Bearer 令牌，成功时返回设备 ID。
// LastSeenAt 仅在内存中更新以减少每次重连的磁盘写入，重启后按最近连接重新记录。
func (s *AuthStore) Authenticate(r *http.Request) (string, error) {
	raw := strings.TrimSpace(r.Header.Get("Authorization"))
	token, ok := strings.CutPrefix(raw, "Bearer ")
	if !ok {
		return "", ErrUnauthorized
	}
	token = strings.TrimSpace(token)
	if token == "" {
		return "", ErrUnauthorized
	}
	gotHash := hashToken(token)

	s.mu.Lock()
	var matchedID string
	for i := range s.devices {
		if subtle.ConstantTimeCompare([]byte(s.devices[i].TokenHash), []byte(gotHash)) == 1 {
			s.devices[i].LastSeenAt = time.Now().UTC()
			matchedID = s.devices[i].ID
			break
		}
	}
	s.mu.Unlock()
	if matchedID == "" {
		return "", ErrUnauthorized
	}
	return matchedID, nil
}

// ListDevices 返回所有已配对设备快照（按创建时间倒序）。
func (s *AuthStore) ListDevices() []PairedDevice {
	s.mu.Lock()
	out := slices.Clone(s.devices)
	s.mu.Unlock()
	slices.SortFunc(out, func(a, b PairedDevice) int {
		return b.CreatedAt.Compare(a.CreatedAt)
	})
	return out
}

// Revoke 撤销指定设备授权并立即持久化。
func (s *AuthStore) Revoke(deviceID string) error {
	s.mu.Lock()
	idx := slices.IndexFunc(s.devices, func(d PairedDevice) bool { return d.ID == deviceID })
	if idx < 0 {
		s.mu.Unlock()
		return nil
	}
	removed := s.devices[idx]
	s.devices = slices.Delete(s.devices, idx, idx+1)
	if err := s.saveLocked(); err != nil {
		s.devices = slices.Insert(s.devices, idx, removed)
		s.mu.Unlock()
		return err
	}
	delete(s.lastPersist, deviceID)
	s.mu.Unlock()
	s.emitChange()
	return nil
}

func (s *AuthStore) saveLocked() error {
	data, err := json.Marshal(persistedDevices{Devices: s.devices})
	if err != nil {
		return err
	}
	return atomicWriteFile(s.path, data, 0o600)
}

// BuildPairingURI 构造用于二维码展示或剪贴板传递的配对 URI。
func BuildPairingURI(wsURL, fingerprint, code string) string {
	q := url.Values{}
	q.Set("url", wsURL)
	if fingerprint != "" {
		q.Set("fp", fingerprint)
	}
	q.Set("code", code)
	return (&url.URL{
		Scheme:   pairingScheme,
		Host:     pairingHost,
		RawQuery: q.Encode(),
	}).String()
}

// ParsePairingURI 解析二维码或文本配对串，并校验地址、指纹与配对码完整性。
func ParsePairingURI(raw string) (PairingPayload, error) {
	s := strings.TrimSpace(raw)
	u, err := url.Parse(s)
	if err != nil || u.Scheme != pairingScheme || u.Host != pairingHost {
		return PairingPayload{}, errors.New("配对码格式无效，应以 atlas-pair://v1? 开头")
	}
	q := u.Query()
	normURL, err := NormalizeURL(q.Get("url"))
	if err != nil {
		return PairingPayload{}, fmt.Errorf("配对码中的连接地址无效：%w", err)
	}
	fp, err := NormalizeFingerprint(q.Get("fp"))
	if err != nil {
		return PairingPayload{}, err
	}
	code := strings.TrimSpace(q.Get("code"))
	if code == "" {
		return PairingPayload{}, errors.New("配对码缺少一次性验证码")
	}
	if !strings.HasPrefix(normURL, "wss://") {
		return PairingPayload{}, errors.New("配对码必须使用 wss:// 加密连接地址")
	}
	if fp == "" {
		return PairingPayload{}, errors.New("配对码缺少 TLS 证书指纹")
	}
	return PairingPayload{URL: normURL, Fingerprint: fp, Code: code}, nil
}

// Pair 通过证书钉扎的 HTTPS 请求向桌面端 /pair 交换长期 Bearer 令牌。
func Pair(
	ctx context.Context, wsURL, fingerprint, code, deviceName string,
) (PairResponse, error) {
	return PairDevice(ctx, wsURL, fingerprint, code, DeviceInfo{Name: deviceName})
}

// PairDevice 携带完整设备信息向桌面端 /pair 交换长期 Bearer 令牌与桌面主机名。
func PairDevice(
	ctx context.Context, wsURL, fingerprint, code string, info DeviceInfo,
) (PairResponse, error) {
	pairURL, normFP, err := resolvePairEndpoint(wsURL, fingerprint)
	if err != nil {
		return PairResponse{}, err
	}
	tlsCfg, err := PinnedTLSConfig(normFP)
	if err != nil {
		return PairResponse{}, err
	}
	norm := normalizeDeviceInfo(info, "")
	reqPayload := pairRequest{Code: strings.TrimSpace(code), DeviceName: norm.Name}
	if !norm.empty() {
		reqPayload.Device = &norm
	}
	body, err := json.Marshal(reqPayload)
	if err != nil {
		return PairResponse{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, pairURL, bytes.NewReader(body))
	if err != nil {
		return PairResponse{}, err
	}
	req.Header.Set("Content-Type", "application/json")

	hc := &http.Client{Transport: &http.Transport{TLSClientConfig: tlsCfg}}
	defer hc.CloseIdleConnections()

	resp, err := hc.Do(req)
	if err != nil {
		return PairResponse{}, err
	}
	defer resp.Body.Close()

	return parsePairResponse(resp)
}

func resolvePairEndpoint(wsURL, fingerprint string) (string, string, error) {
	normURL, err := NormalizeURL(wsURL)
	if err != nil {
		return "", "", err
	}
	normFP, err := NormalizeFingerprint(fingerprint)
	if err != nil {
		return "", "", err
	}
	u, err := url.Parse(normURL)
	if err != nil {
		return "", "", err
	}
	if normFP != "" && u.Scheme != "wss" {
		return "", "", errors.New("配置了证书指纹时必须使用 wss:// 加密连接")
	}
	if u.Scheme == "wss" {
		u.Scheme = "https"
	} else {
		u.Scheme = "http"
	}
	u.Path = PairPath
	u.RawQuery = ""
	return u.String(), normFP, nil
}

func parsePairResponse(resp *http.Response) (PairResponse, error) {
	respBody, err := io.ReadAll(io.LimitReader(resp.Body, maxPairBodyBytes))
	if err != nil {
		return PairResponse{}, err
	}
	if resp.StatusCode == http.StatusUnauthorized {
		return PairResponse{}, ErrUnauthorized
	}
	if resp.StatusCode != http.StatusOK {
		msg := strings.TrimSpace(string(respBody))
		return PairResponse{}, fmt.Errorf(
			"配对失败（HTTP %d）：%s", resp.StatusCode, cmp.Or(msg, resp.Status),
		)
	}
	var out PairResponse
	if err := json.Unmarshal(respBody, &out); err != nil {
		return PairResponse{}, fmt.Errorf("解析配对响应失败：%w", err)
	}
	if out.Token == "" {
		return PairResponse{}, errors.New("配对响应缺少访问令牌")
	}
	out.DeviceID = sanitizeMetaField(out.DeviceID, maxMetaFieldRunes)
	out.ServerName = sanitizeMetaField(out.ServerName, maxMetaNameRunes)
	return out, nil
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func randomHex(nBytes int) (string, error) {
	buf := make([]byte, nBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}
