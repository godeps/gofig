// Package codec 处理 Figma 本地文件的归档与画布编码。
package codec

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"
)

const (
	maxFileBytes  = 1 << 30
	maxMember     = 512 << 20
	maxExpanded   = 4 << 30
	maxMetadata   = 16 << 20
	maxZIPMembers = 100_000
)

// Archive 按需读取 FIG 归档。调用期间必须保持底层 ReaderAt 可读且内容不变。
type Archive struct {
	source       io.ReaderAt
	size         int64
	zip          *zip.Reader
	members      map[string]*zip.File
	canvas       *zip.File
	sourceCanvas *Canvas
}

// OpenArchive 查找标准、旧版或裸 FIG 画布并检查归档目录的大小和命名。
func OpenArchive(source io.ReaderAt, size int64) (*Archive, error) {
	if size < 12 || size > maxFileBytes {
		return nil, errors.New("FIG 文件大小超限或头部不完整")
	}
	var header [8]byte
	if _, err := source.ReadAt(header[:], 0); err != nil {
		return nil, err
	}
	archive := &Archive{source: source, size: size}
	if kindFromHeader(header[:]) != "" {
		return archive, nil
	}
	reader, err := zip.NewReader(source, size)
	if err != nil {
		return nil, fmt.Errorf("读取 FIG 归档目录: %w", err)
	}
	archive.zip = reader
	if err := archive.indexMembers(); err != nil {
		return nil, err
	}
	return archive, nil
}

func (a *Archive) indexMembers() error {
	if len(a.zip.File) > maxZIPMembers {
		return errors.New("FIG 归档成员数量超限")
	}
	var expanded uint64
	var legacy *zip.File
	a.members = make(map[string]*zip.File, len(a.zip.File))
	for _, member := range a.zip.File {
		if !safeName(member.Name) || a.members[member.Name] != nil {
			return fmt.Errorf("FIG 归档成员名无效或重复: %q", member.Name)
		}
		a.members[member.Name] = member
		if member.UncompressedSize64 > maxMember || (member.Name == "meta.json" && member.UncompressedSize64 > maxMetadata) {
			return fmt.Errorf("FIG 归档成员大小超限: %q", member.Name)
		}
		if member.Flags&0x2041 != 0 || (member.Method != zip.Store && member.Method != zip.Deflate) {
			return fmt.Errorf("FIG 归档成员使用不支持的编码: %q", member.Name)
		}
		if member.Method == zip.Store && member.CompressedSize64 != member.UncompressedSize64 {
			return fmt.Errorf("FIG 归档成员声明的长度不符: %q", member.Name)
		}
		expanded += member.UncompressedSize64
		if expanded > maxExpanded {
			return errors.New("FIG 归档解压大小超限")
		}
		switch member.Name {
		case "canvas.fig", "canvas":
			if a.canvas != nil {
				return errors.New("FIG 归档含有重复画布")
			}
			a.canvas = member
		default:
			if (legacy == nil || member.UncompressedSize64 > legacy.UncompressedSize64) && legacyCanvasName(member.Name) {
				legacy = member
			}
		}
	}
	if a.canvas == nil {
		a.canvas = legacy
	}
	if a.canvas == nil {
		return errors.New("FIG 归档缺少画布")
	}
	return nil
}

func safeName(name string) bool {
	if strings.ContainsAny(name, "\\\x00") {
		return false
	}
	clean := strings.TrimSuffix(name, "/")
	return clean != "." && path.Clean(clean) == clean && !strings.HasPrefix(clean, "/") &&
		clean != ".." && !strings.HasPrefix(clean, "../")
}

func legacyCanvasName(name string) bool {
	if strings.HasSuffix(name, "/") {
		return false
	}
	switch strings.ToLower(path.Ext(name)) {
	case ".png", ".jpg", ".json":
		return false
	default:
		return true
	}
}

// ReadCanvas 解压画布和 schema。图像等资源可单独读取。
func (a *Archive) ReadCanvas(ctx context.Context) (*Canvas, error) {
	return a.readCanvas(ctx, nil)
}

func (a *Archive) readCanvas(ctx context.Context, pipeline *openPipeline) (*Canvas, error) {
	if a.sourceCanvas != nil {
		if e := ctx.Err(); e != nil {
			return nil, e
		}
		return a.sourceCanvas, nil
	}
	if a.zip == nil {
		return readCanvasProgressive(ctx, io.NewSectionReader(a.source, 0, a.size), a.size, pipeline)
	}
	input, err := a.canvas.Open()
	if err != nil {
		return nil, err
	}
	defer input.Close()
	return readCanvasProgressive(ctx, input, int64(a.canvas.UncompressedSize64), pipeline)
}

// ReadMember 返回指定 ZIP 成员。成员不存在时返回 nil。
func (a *Archive) ReadMember(ctx context.Context, name string) ([]byte, error) {
	member := a.members[name]
	if member == nil {
		return nil, nil
	}
	reader, err := member.Open()
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	data, err := readBounded(contextReader{ctx, reader}, int64(member.UncompressedSize64))
	if err != nil {
		return nil, fmt.Errorf("读取 FIG 归档成员 %q: %w", name, err)
	}
	if uint64(len(data)) != member.UncompressedSize64 {
		return nil, fmt.Errorf("FIG 归档成员 %q 的长度不符", name)
	}
	return data, nil
}
