// Package v1 提供带双向 TLS 的 Peek Canvas v1 Go 客户端。
package v1

import (
	"context"

	"github.com/godeps/gofig/canvas"
)

// TLSFiles 指定 CA、客户端证书和私钥的绝对路径。
type TLSFiles = canvas.TLSFiles

// SessionSpec 固定输入修订、参考图片、选区、输出目录和工具预算。
type SessionSpec = canvas.Spec

// Reference 描述一个已校验摘要的本地参考图片。
type Reference = canvas.Reference

// Command 是一次工具调用、图片注册、预览或最终保存。
type Command = canvas.Command

// Reply 携带画布结果及已验证的本地产物元数据。
type Reply = canvas.Reply

// Session 串行接收命令，并在关闭时取消画布流。
type Session = canvas.Session

// Client 连接一个私网 Canvas v1 服务或 gRPC 地址解析目标。
type Client struct {
	remote *canvas.Remote
}

// Connect 装载双向 TLS 凭据并创建 gRPC 客户端。
func Connect(target string, tls TLSFiles) (*Client, error) {
	remote, err := canvas.NewRemote(target, tls)
	if err != nil {
		return nil, err
	}
	return &Client{remote: remote}, nil
}

// Open 为一个任务建立独立的画布会话。
func (c *Client) Open(ctx context.Context, spec SessionSpec) (Session, Reply, error) {
	return c.remote.Open(ctx, spec)
}

// Close 关闭客户端连接。
func (c *Client) Close() error { return c.remote.Close() }
