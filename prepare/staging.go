package prepare

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"hash/crc32"
	"math"
	"os"

	"github.com/godeps/gofig/bundle"
	figcodec "github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/codec/kiwi"
	"github.com/klauspost/compress/zstd"
)

const (
	stageAtSourceRecords = 8_192
	maxStageBytes        = 16 << 30
	minStageCompress     = 256
)

// projectionStage 仅供一次转换使用，压缩各条记录以保留随机读取和确定性 JSON。
type projectionStage struct {
	file          *os.File
	encoder       *zstd.Encoder
	decoder       *zstd.Decoder
	offset        int64
	logicalBytes  int64
	encoded       []byte
	decoded       []byte
	full          map[string]any
	templates     templateStageCodec
	defaults      map[string]map[string]any
	admissionOnly bool
	defaultSizes  map[string]nativeDefaultSize
}

func startProjectionStage(directory string) (*projectionStage, error) {
	encoder, err := zstd.NewWriter(nil, zstd.WithEncoderConcurrency(1), zstd.WithEncoderLevel(zstd.SpeedFastest))
	if err != nil {
		return nil, err
	}
	decoder, err := zstd.NewReader(nil, zstd.WithDecoderConcurrency(1), zstd.WithDecodeAllCapLimit(true),
		zstd.WithDecoderMaxMemory(uint64(bundle.MaxPageBytes)))
	if err != nil {
		_ = encoder.Close()
		return nil, err
	}
	file, err := os.CreateTemp(directory, ".projection-*")
	if err != nil {
		decoder.Close()
		return nil, errors.Join(err, encoder.Close())
	}
	return &projectionStage{file: file, encoder: encoder, decoder: decoder, full: make(map[string]any)}, nil
}

func (s *projectionStage) close() error {
	s.decoder.Close()
	return errors.Join(s.encoder.Close(), s.file.Close(), os.Remove(s.file.Name()))
}

type stagedJSON struct {
	stage *projectionStage
	stageRecord
}

type stageRecord struct {
	offset     int64
	size       uint32
	storedSize uint32
	checksum   uint32
	template   bool
}

func (s *projectionStage) write(value any, template occurrenceTemplate) (stagedJSON, error) {
	data, err := json.Marshal(value, preparedJSONOptions)
	if err != nil {
		return stagedJSON{}, err
	}
	return s.writeRecord(data, int64(len(data)), template)
}

// Native admission still charges the full layer size when data is nil. Its caller
// reads only reusable component templates back from disk.
func (s *projectionStage) writeRecord(data []byte, logicalSize int64, template occurrenceTemplate) (stagedJSON, error) {
	if logicalSize > bundle.MaxPageBytes || logicalSize > maxStageBytes-s.logicalBytes {
		return stagedJSON{}, fmt.Errorf("%w: 准备场景临时文件超过预算", kiwi.ErrLimit)
	}
	reusable := template.Layer != nil
	if reusable {
		var err error
		data, err = s.templates.encode(template)
		if err != nil {
			return stagedJSON{}, err
		}
	}
	if data == nil {
		s.logicalBytes += logicalSize
		return stagedJSON{stage: s}, nil
	}
	if uint64(len(data)) > math.MaxUint32 {
		return stagedJSON{}, fmt.Errorf("%w: 准备场景临时文件超过预算", kiwi.ErrLimit)
	}
	record := stageRecord{offset: s.offset, size: uint32(len(data)), checksum: crc32.ChecksumIEEE(data), template: reusable}
	if len(data) >= minStageCompress && int64(len(data)) <= bundle.MaxPageBytes {
		s.encoded = s.encoder.EncodeAll(data, s.encoded[:0])
		if len(s.encoded) < len(data) {
			data = s.encoded
		}
	}
	if int64(len(data)) > maxStageBytes-s.offset {
		return stagedJSON{}, fmt.Errorf("%w: 准备场景临时文件超过预算", kiwi.ErrLimit)
	}
	record.storedSize = uint32(len(data))
	n, err := s.file.Write(data)
	s.offset += int64(n)
	if err != nil {
		return stagedJSON{}, err
	}
	s.logicalBytes += logicalSize
	return stagedJSON{stage: s, stageRecord: record}, nil
}

func (s *projectionStage) read(record stageRecord) ([]byte, error) {
	if cap(s.encoded) < int(record.storedSize) {
		s.encoded = make([]byte, record.storedSize)
	}
	data := s.encoded[:record.storedSize]
	if _, err := s.file.ReadAt(data, record.offset); err != nil {
		return nil, err
	}
	if record.storedSize != record.size {
		if cap(s.decoded) < int(record.size) {
			s.decoded = make([]byte, record.size)
		}
		var err error
		data, err = s.decoder.DecodeAll(data, s.decoded[:0:record.size])
		if err != nil {
			return nil, err
		}
	}
	if len(data) != int(record.size) || crc32.ChecksumIEEE(data) != record.checksum {
		return nil, errors.New("准备场景临时记录校验失败")
	}
	return data, nil
}

func (s *projectionStage) readTemplate(record stageRecord) (occurrenceTemplate, error) {
	data, err := s.read(record)
	if err != nil {
		return occurrenceTemplate{}, err
	}
	return s.templates.decode(data)
}

func (value stagedJSON) MarshalJSONTo(encoder *jsontext.Encoder) error {
	s := value.stage
	if value.template {
		template, err := s.readTemplate(value.stageRecord)
		if err != nil {
			return err
		}
		completeNode(s.full, template.Layer, s.defaults)
		defer clear(s.full)
		return json.MarshalEncode(encoder, s.full, preparedJSONOptions)
	}
	data, err := s.read(value.stageRecord)
	if err != nil {
		return err
	}
	return encoder.WriteValue(data)
}

type layerPlacement struct {
	children     []figcodec.ID
	component    figcodec.ID
	hasComponent bool
	instance     bool
	variantSet   bool
}

func placementOf(layer map[string]any) layerPlacement {
	kind, _ := layer["type"].(string)
	placement := layerPlacement{instance: kind == "INSTANCE", variantSet: kind == "COMPONENT_SET"}
	if key, _ := layer["componentId"].(string); key != "" {
		id, err := figcodec.ParseID(key)
		placement.component, placement.hasComponent = id, err == nil
	}
	if children, _ := layer["childIds"].([]string); len(children) != 0 {
		placement.children = make([]figcodec.ID, 0, len(children))
		for _, key := range children {
			if child, err := figcodec.ParseID(key); err == nil {
				placement.children = append(placement.children, child)
			}
		}
	}
	return placement
}

type stagedLayer struct {
	stageRecord
	source    figcodec.ID
	placement layerPlacement
}

func (p *sceneProjection) stageLayer(id figcodec.ID) error {
	return p.stageProjectionLayer(id, id, occurrenceTemplate{})
}

func (p *sceneProjection) stageProjectionLayer(id, source figcodec.ID, template occurrenceTemplate) error {
	node := p.nodes[id]
	if node == nil {
		return fmt.Errorf("准备包缺少图层 %s", id)
	}
	var payload stagedJSON
	var err error
	if p.stage.admissionOnly {
		payload, err = p.stage.validateLayer(node, template)
	} else {
		completeNode(p.stage.full, node, p.defaults)
		payload, err = p.stage.write(p.stage.full, template)
		clear(p.stage.full)
	}
	if err != nil {
		return err
	}
	stored := stagedLayer{stageRecord: payload.stageRecord, source: source, placement: placementOf(node)}
	p.staged[id] = stored
	delete(p.nodes, id)
	return nil
}

func (p *projectionLayers) pageLayer(id figcodec.ID) (any, layerPlacement) {
	if stored, found := p.staged[id]; found {
		return stagedJSON{stage: p.stage, stageRecord: stored.stageRecord}, stored.placement
	}
	layer := p.nodes[id]
	return layer, placementOf(layer)
}

// 实例展开结束后再无模板读取；只保留首屏目录的页壳与单页遍历所需的紧凑索引。
func (p *sceneProjection) stageExpandedComponents(ctx context.Context) error {
	shells := map[figcodec.ID]bool{p.document.Root(): true}
	for _, page := range p.document.Pages() {
		shells[page] = true
	}
	for id := range p.nodes {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !shells[id] {
			if err := p.stageLayer(id); err != nil {
				return err
			}
		}
	}
	p.componentCache = componentLayerCache{}
	p.stage.templates.data = nil
	p.stage.templates.ids = nil
	p.sourceCornerRadii, p.sourceLayouts, p.styles = nil, nil, nil
	return nil
}
