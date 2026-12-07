// Package canvas 连接本地或远端的 OpenPencil 无界面画布。
package canvas

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"os"
	"path/filepath"
	"time"
)

const (
	maxFIG       = 256 << 20
	maxImage     = 8 << 20
	maxRefBytes  = 16 << 20
	maxWireBytes = 9 << 20
	chunkBytes   = 256 << 10
	maxDuration  = 30 * time.Minute
)

// ErrUnavailable 表示画布进程或远端服务不可用。
var ErrUnavailable = errors.New("canvas worker unavailable")

// ErrProtocol 表示画布响应或传输内容不符合协议。
var ErrProtocol = errors.New("invalid canvas protocol")

// Reference 是校验过的本地图片。
type Reference struct {
	Path     string `json:"path"`
	Name     string `json:"name"`
	SHA256   string `json:"sha256"`
	Required bool   `json:"required,omitzero"`
}

// Skill 是受信调度器随本次设计任务提供的内存内技能说明。
type Skill struct {
	Name         string `json:"name"`
	Description  string `json:"description"`
	Instructions string `json:"instructions"`
}

// Artifact 描述画布在固定输出目录写入的文件。
type Artifact struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

// Spec 固定当前会话使用的本地文件、选区和工具预算。
type Spec struct {
	RunID        string
	InputPath    string
	OutputDir    string
	SelectionIDs []string
	References   []Reference
	Skills       []Skill
	MaxSteps     int
}

// Command 是单次画布操作。
type Command struct {
	Action       string         `json:"action"`
	Name         string         `json:"name,omitzero"`
	Args         jsontext.Value `json:"args,omitzero"`
	Reference    *Reference     `json:"reference,omitzero"`
	ExpectedText string         `json:"expectedText,omitzero"`
}

// Tool 描述画布提供的操作及参数 JSON schema。
type Tool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters"`
}

// Image 携带画布预览的媒体类型及 Base64 内容。
type Image struct{ MIME, Base64 string }

// Reply 是画布操作结果和已验收的产物描述。
type Reply struct {
	Text, Error, Instructions, DesignName string
	Tools                                 []Tool
	Images                                []Image
	Image                                 *Image
	Baseline                              *Artifact
	Output, Preview                       Artifact
	Revision                              int
	TextLayoutChecked                     bool
}

// Session 同一时间只处理一个命令；关闭时释放当前画布。
type Session interface {
	Do(Command) (Reply, error)
	Close()
}

// Backend 为一个任务建立独立画布会话。
type Backend interface {
	Open(context.Context, Spec) (Session, Reply, error)
}

// CheckExecutable 校验管理员配置的画布程序。
func CheckExecutable(path string) error {
	info, err := os.Stat(path)
	if err != nil || !filepath.IsAbs(path) || !info.Mode().IsRegular() || info.Mode().Perm()&0111 == 0 {
		return ErrUnavailable
	}
	return nil
}
