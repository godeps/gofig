package render

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// LoadFontManifest 验证项目字体清单并返回绝对路径与默认字体。
func LoadFontManifest(manifest, preferred string) ([]string, string, error) {
	file, err := os.Open(manifest)
	if err != nil {
		return nil, "", err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, 1<<20+1))
	if err != nil {
		return nil, "", err
	}
	type faceFile struct {
		Family     string `json:"family"`
		File       string `json:"file"`
		SHA256     string `json:"sha256"`
		ByteLength int64  `json:"byteLength"`
	}
	var config struct {
		Version         int        `json:"version"`
		Faces           []faceFile `json:"faces"`
		NativeFallbacks []faceFile `json:"nativeFallbacks"`
	}
	if len(data) > 1<<20 || json.Unmarshal(data, &config) != nil ||
		config.Version != 1 || len(config.Faces) == 0 || len(config.Faces)+len(config.NativeFallbacks) > 512 {
		return nil, "", errors.New("无效的 FIG 原生渲染字体清单")
	}
	root, err := filepath.Abs(filepath.Dir(manifest))
	if err != nil {
		return nil, "", err
	}
	verified := make(map[string]string)
	var paths []string
	var first string
	for i, face := range append(config.Faces, config.NativeFallbacks...) {
		if face.Family == "" || !filepath.IsLocal(face.File) || face.ByteLength < 1 ||
			face.ByteLength > 64<<20 || len(face.SHA256) != sha256.Size*2 {
			return nil, "", errors.New("FIG 原生渲染字体声明无效")
		}
		location := filepath.Join(root, face.File)
		if known, found := verified[location]; found {
			if known != face.SHA256 {
				return nil, "", errors.New("同一个 FIG 字体文件声明了不同摘要")
			}
		} else {
			if err := verifyFont(location, face.SHA256, face.ByteLength); err != nil {
				return nil, "", fmt.Errorf("校验 FIG 渲染字体 %q: %w", face.Family, err)
			}
			verified[location] = face.SHA256
			paths = append(paths, location)
		}
		if i < len(config.Faces) && (first == "" || face.Family == preferred) {
			first = face.Family
		}
	}
	return paths, first, nil
}

func verifyFont(path, expected string, size int64) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() != size {
		return errors.New("字体文件长度与清单不符")
	}
	digest := sha256.New()
	written, err := io.Copy(digest, io.LimitReader(file, size+1))
	if err != nil {
		return err
	}
	if written != size || hex.EncodeToString(digest.Sum(nil)) != expected {
		return errors.New("字体文件摘要不符")
	}
	return nil
}
