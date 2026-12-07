// Package bundle 定义 FIG 渐进读取包的文件合同和校验接口。
package bundle

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"io"
	"strings"
	"unicode/utf16"
)

// Schema 与 ParserVersion 同时绑定 converter 和前端读包协议；变更转换语义必须升级版本。
const Schema = "peek.prepared-design/v1"

// ParserVersion 绑定旧版转换器及固定修订的 JSON 对象。
const ParserVersion = "peek-fig-review-1"

// LargeSchema 使用有界 gzip 对象传输超过普通场景预算的准备包。
const LargeSchema = "peek.prepared-design/v2"

// GoParserVersion 绑定 Go 场景投影及其派生产物。
const GoParserVersion = "peek-fig-review-go-1"

// LargeGoParserVersion 固定独立的大稿导入队列、编码和资源预算。
const LargeGoParserVersion = "peek-fig-review-go-2"

// CompactGoParserVersion 由普通 Go worker 按需生成分页依赖较小的压缩包。
const CompactGoParserVersion = "peek-fig-review-go-compact-1"

// MaxCompactSourceBytes 将可选二次派生限制在已通过普通导入的小原件。
const MaxCompactSourceBytes = 8 << 20

// ConverterUnsupportedExitCode 表示 Go 转换器拒绝尚不能保真转换的输入。
const ConverterUnsupportedExitCode = 78

// ConverterLargeSceneExitCode 仅表示普通队列的场景节点预算不足。
const ConverterLargeSceneExitCode = 79

// KnownParserVersion 检查是否可读取该版本的准备包。
func KnownParserVersion(version string) bool {
	return version == ParserVersion || version == GoParserVersion || version == LargeGoParserVersion || version == CompactGoParserVersion
}

// 这些硬上限保护单个转换任务和 HTTP 对象；不是已验收文件大小声明。
const (
	MaxSourceBytes        int64 = 1 << 30
	MaxOutputBytes        int64 = 4 << 30
	MaxManifestBytes      int64 = 8 << 20
	MaxPageBytes          int64 = 16 << 20
	MaxAssetBytes         int64 = 64 << 20
	MaxObjects                  = 100000
	MaxPages                    = 10000
	MaxNodes              int64 = 200000
	MaxLargeNodes         int64 = 1_200_000
	MaxLargePageNodes     int64 = 350_000
	MaxDecodedOutputBytes int64 = 16 << 30
	ManifestObjectID            = "manifest"
)

// ErrInvalidBundle 表示转换产物无法安全按固定修订发布。
var ErrInvalidBundle = errors.New("invalid prepared design bundle")

// Source 绑定实际验证过的原件，不包含任何下载凭据。
type Source struct {
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

// Reference 将逻辑入口关联到受保护的派生对象。
type Reference struct {
	ObjectID string `json:"objectId"`
	URL      string `json:"url,omitempty"`
}

// Page 只描述页目录；节点和跨页读取依赖由同一个 converter 生成。
type Page struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	ObjectID     string `json:"objectId"`
	InternalOnly bool   `json:"internalOnly"`
	NodeCount    int64  `json:"nodeCount"`
	URL          string `json:"url,omitempty"`
}

// Asset 保留资源逻辑标识，图像内容不嵌入目录 JSON。
type Asset struct {
	ID       string `json:"id"`
	ObjectID string `json:"objectId"`
	Width    *int64 `json:"width,omitempty"`
	Height   *int64 `json:"height,omitempty"`
	URL      string `json:"url,omitempty"`
}

// Object 描述一个有界文件，path 只用于受信任转换器的本地输出目录。
type Object struct {
	ID            string `json:"id"`
	Path          string `json:"path"`
	Type          string `json:"type"`
	Size          int64  `json:"size"`
	SHA256        string `json:"sha256"`
	ContentType   string `json:"contentType"`
	Encoding      string `json:"encoding,omitempty"`
	DecodedSize   int64  `json:"decodedSize,omitzero"`
	DecodedSHA256 string `json:"decodedSha256,omitempty"`
	URL           string `json:"url,omitempty"`
}

// Manifest 是 Go、同一 FIG reader 和浏览器共同使用的只读包合同。
type Manifest struct {
	Schema           string    `json:"schema"`
	ParserVersion    string    `json:"parserVersion"`
	ConverterVersion string    `json:"converterVersion,omitempty"`
	Source           Source    `json:"source"`
	Bootstrap        Reference `json:"bootstrap"`
	Pages            []Page    `json:"pages"`
	Assets           []Asset   `json:"assets"`
	Objects          []Object  `json:"objects"`
	ReviewOnly       bool      `json:"reviewOnly"`
	TotalNodes       int64     `json:"totalNodes"`
	Diagnostics      struct {
		Count int64 `json:"count"`
	} `json:"diagnostics"`
}

// ReadManifest 在分配前限制清单字节数，并拒绝重复字段及不一致的对象引用。
func ReadManifest(reader io.Reader, expected Source) (*Manifest, []byte, error) {
	data, err := io.ReadAll(io.LimitReader(reader, MaxManifestBytes+1))
	if err != nil {
		return nil, nil, err
	}
	if int64(len(data)) > MaxManifestBytes {
		return nil, nil, ErrInvalidBundle
	}
	var manifest Manifest
	if err := json.Unmarshal(data, &manifest); err != nil {
		return nil, nil, ErrInvalidBundle
	}
	if err := manifest.Validate(expected); err != nil {
		return nil, nil, err
	}
	return &manifest, data, nil
}

// Validate 校验传输边界，节点语义继续由已有 FIG reader 负责。
func (m *Manifest) Validate(expected Source) error {
	large := m.Schema == LargeSchema
	maxNodes := MaxNodes
	if large {
		if (m.ParserVersion != LargeGoParserVersion && m.ParserVersion != CompactGoParserVersion) || m.ConverterVersion != "" {
			return ErrInvalidBundle
		}
		if m.ParserVersion == LargeGoParserVersion {
			maxNodes = MaxLargeNodes
		} else if expected.Size > MaxCompactSourceBytes {
			return ErrInvalidBundle
		}
	}
	if (!large && (m.Schema != Schema || (m.ParserVersion == LargeGoParserVersion || m.ParserVersion == CompactGoParserVersion))) || !KnownParserVersion(m.ParserVersion) || !m.ReviewOnly || m.Source != expected || !validDigest(expected.SHA256) || expected.Size <= 0 || expected.Size > MaxSourceBytes || len(m.Objects) == 0 || len(m.Objects) > MaxObjects || len(m.Pages) == 0 || len(m.Pages) > MaxPages || len(m.Assets) > MaxObjects || m.TotalNodes < 0 || m.TotalNodes > maxNodes || m.Diagnostics.Count < 0 {
		return ErrInvalidBundle
	}
	if m.ConverterVersion != "" && (m.ParserVersion != GoParserVersion || m.ConverterVersion != ParserVersion) {
		return ErrInvalidBundle
	}
	objects := make(map[string]Object, len(m.Objects))
	paths := make(map[string]bool, len(m.Objects))
	var total, decodedTotal int64
	for _, object := range m.Objects {
		_, duplicate := objects[object.ID]
		if !validID(object.ID) || object.ID == ManifestObjectID || duplicate || !validPath(object.Path) || paths[object.Path] || !validDigest(object.SHA256) || object.Size <= 0 || object.URL != "" {
			return ErrInvalidBundle
		}
		decoded := object.Size
		encoded := object.Encoding != "" || object.DecodedSize != 0 || object.DecodedSHA256 != ""
		maximum := MaxPageBytes
		switch object.Type {
		case "bootstrap", "page":
			if large {
				if object.Encoding != "gzip" || object.ContentType != "application/gzip" || !strings.HasSuffix(object.Path, ".gz") || !validDigest(object.DecodedSHA256) || object.DecodedSize < 1 || object.DecodedSize > MaxPageBytes {
					return ErrInvalidBundle
				}
				decoded = object.DecodedSize
			} else if encoded || object.ContentType != "application/json" || !strings.HasSuffix(object.Path, ".json") {
				return ErrInvalidBundle
			}
		case "asset":
			maximum = MaxAssetBytes
			if encoded || object.ContentType != "application/octet-stream" || !strings.HasSuffix(object.Path, ".bin") {
				return ErrInvalidBundle
			}
		default:
			return ErrInvalidBundle
		}
		if object.Size > maximum {
			return ErrInvalidBundle
		}
		total += object.Size
		decodedTotal += decoded
		if total > MaxOutputBytes-MaxManifestBytes || decodedTotal > MaxDecodedOutputBytes-MaxManifestBytes {
			return ErrInvalidBundle
		}
		objects[object.ID], paths[object.Path] = object, true
	}
	if objects[m.Bootstrap.ObjectID].Type != "bootstrap" || m.Bootstrap.URL != "" {
		return ErrInvalidBundle
	}
	pageIDs := make(map[string]bool, len(m.Pages))
	visible := false
	for _, page := range m.Pages {
		if page.ID == "" || textLength(page.ID) > 256 || textLength(page.Name) > 4096 || pageIDs[page.ID] || page.NodeCount < 0 || page.NodeCount > m.TotalNodes || (large && page.NodeCount > MaxLargePageNodes) || page.URL != "" || objects[page.ObjectID].Type != "page" {
			return ErrInvalidBundle
		}
		pageIDs[page.ID] = true
		visible = visible || !page.InternalOnly
	}
	if !visible {
		return ErrInvalidBundle
	}
	assetIDs := make(map[string]bool, len(m.Assets))
	for _, asset := range m.Assets {
		if asset.ID == "" || textLength(asset.ID) > 256 || assetIDs[asset.ID] || asset.Width != nil && *asset.Width < 1 || asset.Height != nil && *asset.Height < 1 || asset.URL != "" || objects[asset.ObjectID].Type != "asset" {
			return ErrInvalidBundle
		}
		assetIDs[asset.ID] = true
	}
	return nil
}

func validID(value string) bool {
	if value == "" || len(value) > 100 {
		return false
	}
	for _, r := range value {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return false
		}
	}
	return true
}

func validPath(value string) bool {
	if value == "" || len(value) > 120 || value == "manifest.json" {
		return false
	}
	name, extension, found := strings.Cut(value, ".")
	if !found || name == "" || extension != "json" && extension != "bin" && extension != "gz" {
		return false
	}
	for _, r := range name {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return false
		}
	}
	return true
}

// textLength 与浏览器 schema 的 UTF-16 字符串长度上限一致。
func textLength(value string) int { return len(utf16.Encode([]rune(value))) }

func validDigest(value string) bool {
	decoded, err := hex.DecodeString(value)
	return err == nil && len(decoded) == 32 && value == strings.ToLower(value)
}

// Digest 返回不可变小产物的 SHA-256。
func Digest(value []byte) string {
	sum := sha256.Sum256(value)
	return hex.EncodeToString(sum[:])
}
