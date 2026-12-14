// Package prepare 将 Go FIG 文档投影为 Peek 的版本化读包格式。
package prepare

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"fmt"
	"image"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/godeps/gofig/bundle"
	figcodec "github.com/godeps/gofig/codec"
)

// CheckCompatibility 检查文档能否进入原生工作流。遇到未支持的语义时返回 ErrUnsupported。
func CheckCompatibility(ctx context.Context, doc *figcodec.Document) error {
	return CheckCompatibilityFor(ctx, doc)
}

// CheckCompatibilityFor 校验选中图层或页及其来源；空选区校验所有公开页。
func CheckCompatibilityFor(ctx context.Context, doc *figcodec.Document, roots ...figcodec.ID) error {
	return CheckCompatibilityWithDrawing(ctx, doc, nil, roots...)
}

// CheckCompatibilityWithDrawing 在有原生引擎时验证所选范围内每个实际放置的绘制指令。
// 单独准备审阅包的调用者仍可使用不依赖字体与渲染器的静态检查。
func CheckCompatibilityWithDrawing(ctx context.Context, doc *figcodec.Document, check func(context.Context, figcodec.ID) error, roots ...figcodec.ID) error {
	return CheckCompatibilityWithOptions(ctx, doc, CompatibilityOptions{Drawing: check}, roots...)
}

// CompatibilityOptions explicitly selects the bounded admission profile.
// Large enables the existing large-scene node budget and disk-backed stage;
// it does not relax any native drawing or semantic checks. Drawing is the
// actual placement checker supplied by a native renderer/layout view.
type CompatibilityOptions struct {
	Large   bool
	Drawing func(context.Context, figcodec.ID) error
}

// CheckCompatibilityWithOptions checks all public pages or explicitly
// selected roots, without publishing a review bundle or modifying the
// source. The default profile is identical to CheckCompatibility.
func CheckCompatibilityWithOptions(ctx context.Context, doc *figcodec.Document, opts CompatibilityOptions, roots ...figcodec.ID) (err error) {
	if doc == nil {
		return errors.New("FIG document required")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	doc, err = doc.ResolvedBooleanEdits(ctx)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrUnsupported, err)
	}
	var stage *projectionStage
	if opts.Large || doc.NodeCount() >= stageAtSourceRecords {
		stage, err = startProjectionStage(os.TempDir())
		if err != nil {
			return err
		}
		// This entry point discards the scene after checking every occurrence.
		// Callers that request a projected scene still need all layers to be readable.
		stage.admissionOnly = true
		defer func() {
			if closeErr := stage.close(); closeErr != nil {
				err = errors.Join(err, closeErr)
			}
		}()
	}
	_, err = projectScopedScene(ctx, doc, stage, true, opts.Large, opts.Drawing, roots...)
	return err
}

// Prepare 生成供浏览器渐进加载的清单和内容寻址对象。
func Prepare(ctx context.Context, source, destination string) (*bundle.Manifest, error) {
	return prepare(ctx, source, destination, bundle.GoParserVersion)
}

// PrepareLarge 使用独立队列的场景和解码预算，始终写入版本固定的压缩准备包。
func PrepareLarge(ctx context.Context, source, destination string) (*bundle.Manifest, error) {
	return prepare(ctx, source, destination, bundle.LargeGoParserVersion)
}

// PrepareCompact 在普通预算内生成可按需读取跨页变体的 v2 准备包。
func PrepareCompact(ctx context.Context, source, destination string) (*bundle.Manifest, error) {
	return prepare(ctx, source, destination, bundle.CompactGoParserVersion)
}

func prepare(ctx context.Context, source, destination, parser string) (manifest *bundle.Manifest, err error) {
	if !filepath.IsAbs(source) || !filepath.IsAbs(destination) {
		return nil, errors.New("准备包输入和输出路径须为绝对路径")
	}
	if err := prepareDirectory(destination); err != nil {
		return nil, err
	}
	file, err := os.Open(source)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() < 1 || info.Size() > bundle.MaxSourceBytes || (parser == bundle.CompactGoParserVersion && info.Size() > bundle.MaxCompactSourceBytes) {
		return nil, errors.New("FIG 输入必须是有界的普通文件")
	}
	raw, err := figcodec.OpenArchive(file, info.Size())
	if err != nil {
		return nil, err
	}
	doc, err := figcodec.OpenDocument(ctx, raw)
	if err != nil {
		return nil, err
	}
	var stage *projectionStage
	large := parser == bundle.LargeGoParserVersion
	if large || doc.NodeCount() >= stageAtSourceRecords {
		// 导入 worker 将 TMPDIR 设为任务目录，发布对象目录只计入最终对象。
		stage, err = startProjectionStage(os.TempDir())
		if err != nil {
			return nil, err
		}
		defer func() {
			if closeErr := stage.close(); closeErr != nil {
				manifest, err = nil, errors.Join(err, closeErr)
			}
		}()
	}
	projection, err := projectScene(ctx, doc, stage, false, large)
	if err != nil {
		return nil, err
	}
	digest, err := sourceDigest(ctx, file, info.Size())
	if err != nil {
		return nil, err
	}
	// 普通投影已检查所有源层和实例的节点预算。仅发布阶段选择按需变体。
	projection.compact = parser == bundle.CompactGoParserVersion
	origin := bundle.Source{SHA256: digest, Size: info.Size()}
	return writePrepared(ctx, destination, origin, projection)
}

func prepareDirectory(destination string) error {
	if err := os.MkdirAll(destination, 0o700); err != nil {
		return err
	}
	info, err := os.Lstat(destination)
	if err != nil || !info.IsDir() {
		return errors.New("准备包输出须为真实目录")
	}
	contents, err := os.ReadDir(destination)
	if err != nil {
		return err
	}
	if len(contents) != 0 {
		return errors.New("准备包输出目录须为空")
	}
	return nil
}

func sourceDigest(ctx context.Context, file *os.File, size int64) (string, error) {
	digest := sha256.New()
	reader := io.NewSectionReader(file, 0, size)
	buffer := make([]byte, 256<<10)
	var processed int64
	for {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		n, err := reader.Read(buffer)
		processed += int64(n)
		_, _ = digest.Write(buffer[:n])
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}
	}
	if info, err := file.Stat(); err != nil || info.Size() != size || processed != size {
		return "", errors.New("FIG 原件大小在转换过程中变化")
	}
	return hex.EncodeToString(digest.Sum(nil)), nil
}

func writePrepared(ctx context.Context, destination string, origin bundle.Source, scene *sceneProjection) (*bundle.Manifest, error) {
	writer := preparedWriter{ctx: ctx, directory: destination, ids: make(map[string]bool),
		defaults: scene.defaults, nodeChunks: make(map[chunkStart][]writtenChunk)}
	manifest := bundle.Manifest{
		Schema: bundle.Schema, ParserVersion: bundle.GoParserVersion,
		Source: origin, ReviewOnly: true, TotalNodes: int64(len(scene.nodes) + len(scene.staged)), Assets: make([]bundle.Asset, 0),
	}
	if scene.large || scene.compact {
		manifest.Schema, manifest.ParserVersion = bundle.LargeSchema, bundle.LargeGoParserVersion
		if scene.compact {
			manifest.ParserVersion = bundle.CompactGoParserVersion
		}
		writer.large = true
	}
	manifest.Diagnostics.Count = scene.diagnostics
	bootstrap, err := writer.writeJSON("bootstrap", map[string]any{
		"schema": "peek.prepared-bootstrap/v1", "graph": scene.bootstrap(),
	})
	if err != nil {
		return nil, err
	}
	manifest.Bootstrap.ObjectID = bootstrap
	pages := scene.publicationPages()
	for _, page := range pages.catalog.Pages {
		page.Name, _ = scene.nodes[page.ID]["name"].(string)
		directory, err := writer.writePage(page, pages.pageNodes(page.ID))
		if err != nil {
			return nil, err
		}
		manifest.Pages = append(manifest.Pages, directory)
	}
	for _, id := range pages.catalog.ImageIDs() {
		data, err := pages.catalog.Image(ctx, id)
		if err != nil {
			return nil, err
		}
		c, _, err := image.DecodeConfig(bytes.NewReader(data))
		if err != nil || c.Width <= 0 || c.Height <= 0 || int64(c.Width)*int64(c.Height) > 64_000_000 {
			return nil, fmt.Errorf("准备包图片 %q 的格式或像素数量无效", id)
		}
		object, err := writer.write("asset", data)
		if err != nil {
			return nil, err
		}
		width, height := int64(c.Width), int64(c.Height)
		manifest.Assets = append(manifest.Assets, bundle.Asset{ID: id, ObjectID: object, Width: &width, Height: &height})
	}
	manifest.Objects = writer.objects
	if err := manifest.Validate(origin); err != nil {
		return nil, err
	}
	if err := writer.writeManifest(&manifest); err != nil {
		return nil, err
	}
	return &manifest, nil
}

type preparedWriter struct {
	ctx          context.Context
	directory    string
	ids          map[string]bool
	defaults     map[string]map[string]any
	nodeChunks   map[chunkStart][]writtenChunk
	objects      []bundle.Object
	bytes        int64
	large        bool
	decodedBytes int64
	compressor   *gzip.Writer
	compressed   bytes.Buffer
}

type chunkStart struct{ first, second string }

type writtenChunk struct {
	object string
	layers []string
}

func (w *preparedWriter) writePage(page figcodec.PublicationPage, entries []preparedEntry) (bundle.Page, error) {
	id := page.ID.String()
	directory := bundle.Page{ID: id, Name: page.Name, InternalOnly: page.Internal, NodeCount: int64(len(entries))}
	if w.large && directory.NodeCount > bundle.MaxLargePageNodes {
		return directory, bundle.ErrInvalidBundle
	}
	chunks, err := w.writeChunks(entries)
	if err != nil {
		return directory, err
	}
	directory.ObjectID, err = w.writeJSON("page", map[string]any{
		"schema": "peek.prepared-page/v1", "pageId": id, "chunks": chunks, "nodeCount": len(entries),
	})
	return directory, err
}

func (w *preparedWriter) writeChunks(entries []preparedEntry) ([]string, error) {
	const prefix = `{"schema":"peek.prepared-nodes/v1","nodes":[`
	var buf bytes.Buffer
	buf.WriteString(prefix)
	chunks := make([]string, 0)
	full := make(map[string]any)
	layers := make([]string, len(entries))
	for i, entry := range entries {
		layers[i], _ = entry[0].(string)
	}
	var encoded []string
	flush := func() error {
		if buf.Len() == len(prefix) {
			return nil
		}
		buf.WriteString("]}")
		id, err := w.write("page", buf.Bytes())
		if err != nil {
			return err
		}
		chunks = append(chunks, id)
		// 只有多层对象才需要索引。单层对象仍由内容摘要自然去重。
		if len(encoded) > 1 {
			start := chunkStart{encoded[0], encoded[1]}
			w.nodeChunks[start] = append(w.nodeChunks[start], writtenChunk{id, slices.Clone(encoded)})
		}
		encoded = encoded[:0]
		buf.Reset()
		buf.WriteString(prefix)
		return nil
	}
	for i := 0; i < len(entries); {
		if err := w.ctx.Err(); err != nil {
			return nil, err
		}
		if chunk := w.reusableChunk(layers[i:]); chunk.object != "" {
			if err := flush(); err != nil {
				return nil, err
			}
			chunks = append(chunks, chunk.object)
			i += len(chunk.layers)
			continue
		}
		entry := entries[i]
		switch node := entry[1].(type) {
		case map[string]any:
			if node == nil {
				return nil, fmt.Errorf("准备包缺少图层 %v", entry[0])
			}
			completeNode(full, node, w.defaults)
			entry[1] = full
		case stagedJSON:
		default:
			return nil, fmt.Errorf("准备包缺少图层 %v", entry[0])
		}
		data, err := json.Marshal(entry, preparedJSONOptions)
		if err != nil {
			return nil, err
		}
		if buf.Len() != len(prefix) && buf.Len()+len(data)+3 > 4<<20 {
			if err := flush(); err != nil {
				return nil, err
			}
		}
		if buf.Len() != len(prefix) {
			buf.WriteByte(',')
		}
		buf.Write(data)
		encoded = append(encoded, layers[i])
		i++
	}
	if err := flush(); err != nil {
		return nil, err
	}
	return chunks, nil
}

func (w *preparedWriter) reusableChunk(layers []string) writtenChunk {
	if len(layers) < 2 {
		return writtenChunk{}
	}
	// 各页引用同一场景图层，只有同序且完整的一段才能复用已写对象。
	for _, chunk := range w.nodeChunks[chunkStart{layers[0], layers[1]}] {
		if len(layers) >= len(chunk.layers) && slices.Equal(layers[:len(chunk.layers)], chunk.layers) {
			return chunk
		}
	}
	return writtenChunk{}
}

func completeNode(dst, source map[string]any, defaults map[string]map[string]any) {
	clear(dst)
	kind, _ := source["type"].(string)
	maps.Copy(dst, defaults[kind])
	maps.Copy(dst, source)
	if runs, ok := source["styleRuns"].([]map[string]any); ok && len(runs) != 0 {
		dst["styleRuns"] = placedTextRuns(dst, runs)
	}
}

func (w *preparedWriter) writeJSON(kind string, value any) (string, error) {
	data, err := json.Marshal(value, preparedJSONOptions)
	if err != nil {
		return "", err
	}
	return w.write(kind, data)
}

func (w *preparedWriter) write(kind string, data []byte) (string, error) {
	if err := w.ctx.Err(); err != nil {
		return "", err
	}
	size := int64(len(data))
	maximum, content, extension := bundle.MaxPageBytes, "application/json", ".json"
	if kind == "asset" {
		maximum, content, extension = bundle.MaxAssetBytes, "application/octet-stream", ".bin"
	}
	if size < 1 || size > maximum {
		return "", bundle.ErrInvalidBundle
	}
	decodedSize := size
	var encoding, decodedDigest string
	if w.large && kind != "asset" {
		encoding, content, extension, decodedDigest = "gzip", "application/gzip", ".gz", bundle.Digest(data)
		w.compressed.Reset()
		if w.compressor == nil {
			var err error
			w.compressor, err = gzip.NewWriterLevel(&w.compressed, gzip.BestSpeed)
			if err != nil {
				return "", err
			}
		} else {
			w.compressor.Reset(&w.compressed)
		}
		if _, err := w.compressor.Write(data); err != nil {
			return "", err
		}
		if err := w.compressor.Close(); err != nil {
			return "", err
		}
		data = w.compressed.Bytes()
		size = int64(len(data))
		if size > maximum {
			return "", bundle.ErrInvalidBundle
		}
	}
	digest := bundle.Digest(data)
	id := kind + "-" + digest
	if w.ids[id] {
		return id, nil
	}
	if len(w.objects) >= bundle.MaxObjects || w.bytes+size > bundle.MaxOutputBytes-bundle.MaxManifestBytes || w.decodedBytes+decodedSize > bundle.MaxDecodedOutputBytes-bundle.MaxManifestBytes {
		return "", bundle.ErrInvalidBundle
	}
	name := id + extension
	if err := writeNewFile(filepath.Join(w.directory, name), data); err != nil {
		return "", err
	}
	w.ids[id], w.bytes = true, w.bytes+size
	w.decodedBytes += decodedSize
	var logicalSize int64
	if encoding != "" {
		logicalSize = decodedSize
	}
	w.objects = append(w.objects, bundle.Object{
		Encoding: encoding, DecodedSize: logicalSize, DecodedSHA256: decodedDigest,
		ID: id, Path: name, Type: kind, Size: size, SHA256: digest, ContentType: content,
	})
	return id, nil
}

func (w *preparedWriter) writeManifest(manifest *bundle.Manifest) error {
	if err := w.ctx.Err(); err != nil {
		return err
	}
	data, err := json.Marshal(manifest, json.Deterministic(true))
	if err != nil {
		return err
	}
	if int64(len(data)) > bundle.MaxManifestBytes {
		return bundle.ErrInvalidBundle
	}
	temp, err := os.CreateTemp(w.directory, ".manifest-*")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	_, err = temp.Write(data)
	if err = errors.Join(err, temp.Close()); err != nil {
		return err
	}
	return os.Link(temp.Name(), filepath.Join(w.directory, "manifest.json"))
}

func writeNewFile(path string, data []byte) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = file.Write(data)
	return errors.Join(err, file.Close())
}
