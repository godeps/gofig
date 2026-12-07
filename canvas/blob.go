package canvas

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"regexp"

	"github.com/godeps/gofig/canvas/wire"
)

var shaPattern = regexp.MustCompile(`^[a-f0-9]{64}$`)

func validBlob(blob *wire.Blob, limit int64) bool {
	return blob != nil && blob.Size > 0 && blob.Size <= limit && shaPattern.MatchString(blob.Sha256)
}

func openBlob(path string) (*os.File, int64, error) {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return nil, 0, ErrProtocol
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, 0, err
	}
	return file, info.Size(), nil
}

func describeBlob(path, digest string, limit int64) (*wire.Blob, error) {
	file, size, err := openBlob(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	if size < 1 || size > limit {
		return nil, ErrProtocol
	}
	if digest == "" {
		hash := sha256.New()
		n, err := io.Copy(hash, io.LimitReader(file, size+1))
		if err != nil || n != size {
			return nil, ErrProtocol
		}
		digest = hex.EncodeToString(hash.Sum(nil))
	}
	blob := &wire.Blob{Size: size, Sha256: digest}
	if !validBlob(blob, limit) {
		return nil, ErrProtocol
	}
	return blob, nil
}

func sendBlob(path string, blob *wire.Blob, limit int64, send func([]byte) error) error {
	if !validBlob(blob, limit) {
		return ErrProtocol
	}
	file, size, err := openBlob(path)
	if err != nil {
		return err
	}
	defer file.Close()
	if blob.Size != size {
		return ErrProtocol
	}
	buf := make([]byte, chunkBytes)
	for remaining := size; remaining != 0; {
		part := buf[:min(remaining, int64(len(buf)))]
		if _, err := io.ReadFull(file, part); err != nil {
			return err
		}
		// gRPC 允许追踪器在 Send 返回后读取消息，因此不复用分块的底层内存。
		if err := send(bytes.Clone(part)); err != nil {
			return err
		}
		remaining -= int64(len(part))
	}
	return nil
}

func receiveBlob(path string, blob *wire.Blob, limit int64, recv func() ([]byte, error)) error {
	if !validBlob(blob, limit) {
		return ErrProtocol
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".canvas-transfer-")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	hash := sha256.New()
	out := io.MultiWriter(file, hash)
	for remaining := blob.Size; remaining != 0; {
		part, err := recv()
		if err != nil {
			return err
		}
		if len(part) == 0 || len(part) > chunkBytes || int64(len(part)) > remaining {
			return ErrProtocol
		}
		if _, err = out.Write(part); err != nil {
			return err
		}
		remaining -= int64(len(part))
	}
	if hex.EncodeToString(hash.Sum(nil)) != blob.Sha256 {
		return ErrProtocol
	}
	if err := file.Close(); err != nil {
		return err
	}
	// 仅在完整校验后注册文件，且不能覆盖已有输入或候选。
	return os.Link(file.Name(), path)
}
