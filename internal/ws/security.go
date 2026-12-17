package ws

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/coder/websocket"
)

const (
	// PairPath 是桌面端用于一次性配对码换取设备令牌的 HTTP 端点。
	PairPath = "/pair"
	// CloseUnauthorized 在设备令牌被撤销或鉴权失效时由服务端主动断开连接。
	CloseUnauthorized = websocket.StatusCode(4003)

	tlsCertFile = "remote-tls.pem"
)

var (
	// ErrUnauthorized 表示远程连接缺少有效 Bearer 令牌或设备授权已被撤销。
	ErrUnauthorized = errors.New("未授权或设备令牌已失效")
	// ErrFingerprintMismatch 表示远端 TLS 证书 SHA-256 指纹与客户端钉扎值不一致。
	ErrFingerprintMismatch = errors.New("服务端 TLS 证书指纹不匹配")
)

// CertFingerprint 计算 X.509 DER 证书字节的 64 位小写十六进制 SHA-256 指纹。
func CertFingerprint(der []byte) string {
	sum := sha256.Sum256(der)
	return hex.EncodeToString(sum[:])
}

// NormalizeFingerprint 规范化用户或配对码中的 SHA-256 指纹（去除 sha256: 前缀、冒号与空白）。
func NormalizeFingerprint(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", nil
	}
	s = strings.TrimPrefix(strings.ToLower(s), "sha256:")
	s = strings.ReplaceAll(s, ":", "")
	s = strings.ReplaceAll(s, " ", "")
	s = strings.ReplaceAll(s, "-", "")
	if len(s) != sha256.Size*2 {
		return "", errors.New("证书指纹格式无效，需为 64 位十六进制 SHA-256")
	}
	if _, err := hex.DecodeString(s); err != nil {
		return "", errors.New("证书指纹包含非法字符")
	}
	return s, nil
}

// FormatFingerprint 将 64 位十六进制指纹格式化为便于核对的大写分组摘要。
func FormatFingerprint(fp string) string {
	if len(fp) != sha256.Size*2 {
		return fp
	}
	upper := strings.ToUpper(fp)
	var b strings.Builder
	b.Grow(len(upper) + len(upper)/4)
	for i := 0; i < len(upper); i += 4 {
		if i > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(upper[i : i+4])
	}
	return b.String()
}

// PinnedTLSConfig 构造启用 TLS 1.3 且严格校验叶证书 SHA-256 指纹的客户端配置。
// 自签名桌面端使用变化的内网 IP，故跳过主机名与 CA 校验，改以常量时间比对证书指纹。
func PinnedTLSConfig(fingerprint string) (*tls.Config, error) {
	norm, err := NormalizeFingerprint(fingerprint)
	if err != nil {
		return nil, err
	}
	if norm == "" {
		return &tls.Config{MinVersion: tls.VersionTLS13}, nil
	}
	want, _ := hex.DecodeString(norm)
	return &tls.Config{
		MinVersion:         tls.VersionTLS13,
		InsecureSkipVerify: true, // 仅跳过 CA/主机名，下方 VerifyPeerCertificate 强制校验指纹
		VerifyPeerCertificate: func(rawCerts [][]byte, _ [][]*x509.Certificate) error {
			if len(rawCerts) == 0 {
				return ErrFingerprintMismatch
			}
			got := sha256.Sum256(rawCerts[0])
			if subtle.ConstantTimeCompare(got[:], want) != 1 {
				return ErrFingerprintMismatch
			}
			return nil
		},
	}, nil
}

// LoadOrCreateTLS 从 dir 加载或生成自签名 ECDSA P-256 服务端证书，返回 TLS 配置与叶证书指纹。
func LoadOrCreateTLS(dir string) (*tls.Config, string, error) {
	if strings.TrimSpace(dir) == "" {
		return nil, "", errors.New("TLS 证书目录不能为空")
	}
	path := filepath.Join(dir, tlsCertFile)
	if cert, fp, ok := loadExistingCert(path); ok {
		return serverTLSConfig(cert), fp, nil
	}
	cert, fp, pemBytes, err := generateSelfSignedCert()
	if err != nil {
		return nil, "", err
	}
	if err := atomicWriteFile(path, pemBytes, 0o600); err != nil {
		return nil, "", fmt.Errorf("保存远程访问 TLS 证书失败：%w", err)
	}
	return serverTLSConfig(cert), fp, nil
}

func serverTLSConfig(cert tls.Certificate) *tls.Config {
	return &tls.Config{
		MinVersion:   tls.VersionTLS13,
		Certificates: []tls.Certificate{cert},
	}
}

func loadExistingCert(path string) (tls.Certificate, string, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return tls.Certificate{}, "", false
	}
	cert, err := tls.X509KeyPair(data, data)
	if err != nil || len(cert.Certificate) == 0 {
		return tls.Certificate{}, "", false
	}
	leaf, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil || time.Now().After(leaf.NotAfter.Add(-30*24*time.Hour)) {
		return tls.Certificate{}, "", false
	}
	return cert, CertFingerprint(cert.Certificate[0]), true
}

func generateSelfSignedCert() (tls.Certificate, string, []byte, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, "", nil, fmt.Errorf("生成 TLS 密钥失败：%w", err)
	}
	serialLimit := new(big.Int).Lsh(big.NewInt(1), 128)
	serial, err := rand.Int(rand.Reader, serialLimit)
	if err != nil {
		return tls.Certificate{}, "", nil, fmt.Errorf("生成证书序列号失败：%w", err)
	}
	now := time.Now()
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: "Atlas Remote"},
		NotBefore:    now.Add(-time.Hour),
		NotAfter:     now.Add(10 * 365 * 24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:     []string{"localhost"},
		IPAddresses:  localSANIPs(),
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, key.Public(), key)
	if err != nil {
		return tls.Certificate{}, "", nil, fmt.Errorf("签发自签名证书失败：%w", err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return tls.Certificate{}, "", nil, fmt.Errorf("编码私钥失败：%w", err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	combined := append(certPEM, keyPEM...)
	cert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return tls.Certificate{}, "", nil, err
	}
	return cert, CertFingerprint(der), combined, nil
}

func localSANIPs() []net.IP {
	ips := []net.IP{net.ParseIP("127.0.0.1"), net.ParseIP("::1")}
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return ips
	}
	for _, a := range addrs {
		ipNet, ok := a.(*net.IPNet)
		if !ok || ipNet.IP == nil || ipNet.IP.IsLoopback() || ipNet.IP.IsLinkLocalUnicast() {
			continue
		}
		if v4 := ipNet.IP.To4(); v4 != nil {
			ips = append(ips, v4)
		}
	}
	return ips
}

func atomicWriteFile(path string, data []byte, perm fs.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".atlas-remote-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}
