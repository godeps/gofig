package codec

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/godeps/gofig/codec/kiwi"
)

// InstanceEdit 是实例对根或组件子层保存的覆盖及位置。
type InstanceEdit struct {
	Path               []ID
	Name               *string
	Visible            *bool
	Locked             *bool
	BlendMode          *string
	Opacity            *float32
	ClipsContent       *bool
	Mask               *bool
	MaskType           *string
	CornerRadius       *float32
	CornerRadii        [4]*float32
	SeparateCorners    *bool
	CornerSmoothing    *float32
	PluginData         []PluginDataEntry
	PluginRelaunch     []any
	Prototype          map[string]any
	ExportSettings     []any
	VariableModes      []VariableModeSelection
	Presentation       map[string]any
	CachedPresentation map[string]any
	Size               *[2]float32
	Transform          *[6]float32
	TextData           map[string]any
	TextMetrics        map[string]any
	Hyperlink          map[string]any
	Typography         map[string]any
	FontFeatures       []FontFeature
	FontFeatureTags    []string
	StackMode          string
	StackPrimarySizing string
	StackCounterSizing string
	StackPrimaryAlign  string
	StackCounterAlign  string
	StackAlignContent  string
	StackChildAlign    string
	StackPositioning   string
	StackDistances     map[string]float32
	Parameters         map[string]any
	Consumption        map[string]any
	FillGeometry       []GeometryPath
	StrokeGeometry     []GeometryPath
	VectorNetwork      *VectorNetwork
	FillPaints         []Paint
	StrokePaints       []Paint
	FillStyle          map[string]any
	StrokeStyle        map[string]any
	FillAfterStyle     bool
	StrokeAfterStyle   bool
	FillStyleOnly      bool
	StrokeStyleOnly    bool
	EffectStyle        map[string]any
	Effects            []any
	StrokeAlign        *string
	StrokeWeight       *float32
	StrokeCap          *string
	StrokeJoin         *string
	StrokeMiterLimit   *float32
	DashPattern        []any
	BorderWidths       [4]*float32
	SeparateBorder     *bool

	ComponentAssignments []any
	Replacement          *ID
	OverrideLevel        *int32
	origin               occurrenceOrigin
	placementUnits       float32
	derivedRecord        bool
	pairedLiteralMetrics bool
	swapLimitMatches     [2]bool
	swapGapMatches       bool
	swapPaddingMatches   [4]bool
}

// PlacementUnits 返回展开后该记录的长度转换系数。
func (e InstanceEdit) PlacementUnits() float32 {
	return e.placementUnits
}

// IsDerivedRecord 区分保存的放置缓存和作者的路径声明。
func (e InstanceEdit) IsDerivedRecord() bool {
	return e.derivedRecord
}

// HasPairedTextLiteral reports an explicit literal and layout stored by the
// same physical instance for the same complete override path.
func (e InstanceEdit) HasPairedTextLiteral() bool { return e.pairedLiteralMetrics }

// HasBorderOverride 表示实例单独设置了边框开关或某侧的宽度。
func (e InstanceEdit) HasBorderOverride() bool {
	return e.SeparateBorder != nil || e.BorderWidths != [4]*float32{}
}

// HasStrokeOverride 表示实例覆盖了描边自身的属性。
func (e InstanceEdit) HasStrokeOverride() bool {
	return e.StrokeAlign != nil || e.StrokeWeight != nil || e.StrokeCap != nil || e.StrokeJoin != nil ||
		e.StrokeMiterLimit != nil || e.DashPattern != nil || e.HasBorderOverride()
}

// changesStrokeOutline 排除记录中尚未启用的各边宽度。
func (e InstanceEdit) changesStrokeOutline(node Node) bool {
	if !node.IndependentStrokeWeights {
		e.BorderWidths = [4]*float32{}
	}
	return e.HasStrokeOverride()
}

// HasCornerOverride 表示实例单独设置了圆角半径、独立开关或平滑度。
func (e InstanceEdit) HasCornerOverride() bool {
	return e.CornerRadius != nil || e.CornerRadii != [4]*float32{} || e.SeparateCorners != nil || e.CornerSmoothing != nil
}

// InstanceGeometry 描述一个原生实例的主组件和源记录覆盖。
type InstanceGeometry struct {
	Owner                        ID
	Definition                   ID
	priorDefinition              ID
	MissingDefinition            bool // 有效主组件缺失，只有放置根参与场景。
	ReplacedDefinition           bool // 换件决定改变过此放置的组件。
	structuralRows               []InstanceEdit
	Scale                        float32
	LayoutSnapshot               InstanceLayoutSnapshot
	Overrides                    map[string]InstanceEdit
	Derived                      map[string]InstanceEdit
	PropertyReplacements         map[string]ID
	UnmatchedAssignments         []string                 // 末段没有目标的纯赋值，保留记录而不向其他图层应用。
	UnmatchedHistoricalOverrides []string                 // 已确认的历史属性覆盖原路径。
	HistoricalPaths              []InstancePathDiagnostic // 历史声明的原路径、记录种类及结构来源。
	UnmatchedOverrides           []string
	UnmatchedDerived             []string
	UnavailablePaths             []string // 原始路径经过缺失组件，仅供诊断。
}

// ReplacementAt 返回该放置选择的主组件。显式替换优先于组件属性绑定。
func (g InstanceGeometry) ReplacementAt(path string) ID {
	if edit := g.Overrides[path]; edit.Replacement != nil {
		return *edit.Replacement
	}
	return g.PropertyReplacements[path]
}

// PlacedRootEdit 将根覆盖的尺寸归一到源实例记录保存的放置尺寸。
func PlacedRootEdit(node Node, edit InstanceEdit) InstanceEdit {
	if node.HasSize && edit.Size != nil {
		edit.Size = &[2]float32{node.Width, node.Height}
	}
	return edit
}

// InstancePathKey 将组件内图层路径编码为稳定的映射键。
func InstancePathKey(path []ID) string {
	var b strings.Builder
	for i, id := range path {
		if i != 0 {
			b.WriteByte('/')
		}
		b.WriteString(id.String())
	}
	return b.String()
}

// InstanceGeometry 获取实例的源组件及受支持的覆盖。遇到未知属性时保留原记录并停止投影。
func (d *Document) InstanceGeometry(ctx context.Context, id ID) (InstanceGeometry, error) {
	return d.readInstanceGeometry(ctx, id, nil, false)
}

type instanceEditPathSelector func(path []ID, derived bool, fields []kiwi.EncodedField) (key string, keep bool)

func (d *Document) readInstanceGeometry(ctx context.Context, id ID, selectPath instanceEditPathSelector, skipDerived bool) (InstanceGeometry, error) {
	result := InstanceGeometry{Owner: id, Scale: 1, Overrides: make(map[string]InstanceEdit), Derived: make(map[string]InstanceEdit)}
	node, exists := d.Node(id)
	if !exists || node.Kind != "INSTANCE" || !node.HasSymbol {
		return result, errors.New("FIG 实例缺少有效的主组件")
	}
	result.Definition = node.MainSymbol
	err := d.VisitFields(ctx, id, func(field *kiwi.Field, raw []byte) error {
		switch field.Name {
		case "derivedSymbolDataLayoutVersion":
			if skipDerived {
				return nil
			}
			version, err := readScalar[int32](ctx, field, raw)
			result.LayoutSnapshot.Version = version
			return err
		case "derivedSymbolData":
			if skipDerived {
				return nil
			}
			return d.readInstanceEdits(ctx, field, raw, result.Derived, true, selectPath)
		case "symbolData":
			return visitRecord(ctx, field, raw, func(item *kiwi.Field, raw []byte) error {
				switch item.Name {
				case "symbolID":
					return nil
				case "symbolOverrides":
					return d.readInstanceEdits(ctx, item, raw, result.Overrides, false, selectPath)
				case "uniformScaleFactor":
					scale, err := readScalar[float32](ctx, item, raw)
					if !finite(scale) || scale <= 0 || scale > 1e4 {
						return errors.New("FIG 实例缩放无效")
					}
					result.Scale = scale
					return err
				default:
					return fmt.Errorf("FIG 实例含有未知参数 %q", item.Name)
				}
			})
		}
		return nil
	})
	if err != nil {
		return result, fmt.Errorf("FIG 实例 %s: %w", id, err)
	}
	return result, nil
}

// ChildLayout 查找同一容器中可用的布局差量及影响其流内子项的声明。
func (g InstanceGeometry) ChildLayout(prefix string, children []ID) (InstanceLayoutSnapshot, bool) {
	return g.childLayout(nil, prefix, children)
}

// InstanceChildLayout 用源图层区分作者保存的相同尺寸和确实会移动兄弟的尺寸覆盖。
func (d *Document) InstanceChildLayout(g InstanceGeometry, prefix string, children []ID) (InstanceLayoutSnapshot, bool) {
	return g.childLayout(d, prefix, children)
}

func (g InstanceGeometry) childLayout(document *Document, prefix string, children []ID) (InstanceLayoutSnapshot, bool) {
	snapshot := g.LayoutSnapshot
	var changed bool
	for _, id := range children {
		key := prefix + id.String()
		derived, edit := g.Derived[key], g.Overrides[key]
		snapshot.Bounds = snapshot.Bounds || derived.Size != nil || derived.Transform != nil
		_, grow := edit.StackDistances["stackChildPrimaryGrow"]
		_, minLimit := edit.Presentation["minSize"]
		_, maxLimit := edit.Presentation["maxSize"]
		resized, repositioned, limits := edit.Size != nil, edit.StackPositioning != "", minLimit || maxLimit
		if document != nil {
			if child := document.nodeRef(id); child != nil {
				absolute := child.LayoutAbsolute
				if repositioned {
					absolute = edit.StackPositioning == "ABSOLUTE"
					repositioned = absolute != child.LayoutAbsolute
				}
				// 绝对定位项自身的限制和尺寸不参与兄弟项的排版。加入或退出流仍需证据。
				if absolute && !repositioned {
					continue
				}
				resized = resized && (!child.HasSize || *edit.Size != [2]float32{child.Width, child.Height})
				if limits && child.Kind != "INSTANCE" {
					effective, err := edit.ApplySizeLimits(child.SizeLimits, 1)
					limits = err != nil || !effective.Equal(child.SizeLimits)
				}
			}
		}
		changed = changed || resized || edit.StackChildAlign != "" || repositioned || grow || limits
	}
	return snapshot, changed
}

func (d *Document) readInstanceEdits(ctx context.Context, field *kiwi.Field, raw []byte, result map[string]InstanceEdit, derived bool, selectPath instanceEditPathSelector) error {
	var fields []kiwi.EncodedField
	var fonts map[string]map[string]kiwi.EncodedField
	var bindings map[string]*instanceBindingMerge
	records := 0
	err := field.VisitRecords(ctx, raw, func(def *kiwi.Definition, raw []byte) error {
		records++
		if records > 20_000 {
			return kiwi.ErrLimit
		}
		var path []ID
		fields = fields[:0]
		if err := def.Visit(ctx, raw, func(item *kiwi.Field, raw []byte) error {
			if item.Name == "guidPath" {
				if path != nil {
					return errors.New("单条 FIG 实例覆盖包含多个图层路径")
				}
				var err error
				path, err = readInstancePath(ctx, item, raw)
				return err
			}
			if len(fields) >= 65_536 {
				return kiwi.ErrLimit
			}
			fields = append(fields, kiwi.EncodedField{Field: item, Data: raw})
			return nil
		}); err != nil {
			return err
		}
		if len(path) == 0 {
			if selectPath != nil {
				return nil
			}
			return errors.New("FIG 实例覆盖缺少图层路径")
		}
		key := InstancePathKey(path)
		if selectPath != nil {
			var selected bool
			key, selected = selectPath(path, derived, fields)
			if !selected {
				return nil
			}
		}
		edit := result[key]
		edit.Path = path
		edit.derivedRecord = derived
		var parameters, consumption map[string]any
		var fillPaint, strokePaint, fillStyle, strokeStyle bool
		apply := func(item *kiwi.Field, raw []byte) error {
			if derived && isCachedPresentation(item.Name) {
				value, err := item.DecodeValue(ctx, raw, 65_536)
				if err != nil {
					return err
				}
				if err := checkCachedPresentationValue(item.Name, value); err != nil {
					return err
				}
				if edit.CachedPresentation == nil {
					edit.CachedPresentation = make(map[string]any)
				}
				edit.CachedPresentation[item.Name] = value
				return nil
			}
			switch item.Name {
			case "styleIdForText", "fontName", "fontSize", "lineHeight", "letterSpacing", "textDecoration", "textCase",
				"fontVariations", "detachOpticalSizeFromFontSize", "fontVersion", "textTracking", "textUserLayoutVersion", "textExplicitLayoutVersion",
				"textAutoResize", "textAlignHorizontal", "textAlignVertical", "textTruncation", "textBidiVersion",
				"textDecorationThickness", "textDecorationSkipInk", "textDecorationStyle", "textUnderlineOffset":
				value, err := item.DecodeValue(ctx, raw, 65_536)
				if edit.Typography == nil {
					edit.Typography = make(map[string]any)
				}
				edit.Typography[item.Name] = value
				return err
			case "overriddenSymbolID":
				if derived {
					return fmt.Errorf("FIG 实例派生记录包含主组件替换")
				}
				id, err := readID(ctx, item, raw)
				edit.Replacement = &id
				return err
			case "overrideLevel":
				level, err := readScalar[int32](ctx, item, raw)
				edit.OverrideLevel = &level
				return err
			case "name":
				value, err := readScalar[string](ctx, item, raw)
				edit.Name = &value
				return err
			case "visible":
				value, err := readScalar[bool](ctx, item, raw)
				edit.Visible = &value
				return err
			case "locked":
				if derived {
					return errors.New("FIG 实例派生记录包含锁定覆盖")
				}
				value, err := readScalar[bool](ctx, item, raw)
				edit.Locked = &value
				return err
			case "blendMode":
				value, err := readPaintEnum(ctx, item, raw)
				edit.BlendMode = &value
				return err
			case "opacity":
				value, err := readScalar[float32](ctx, item, raw)
				edit.Opacity = &value
				return err
			case "frameMaskDisabled":
				if derived {
					return errors.New("FIG 实例派生记录包含裁切覆盖")
				}
				disabled, err := readScalar[bool](ctx, item, raw)
				clips := !disabled
				edit.ClipsContent = &clips
				return err
			case "mask":
				if derived {
					return errors.New("FIG 实例派生记录包含蒙版覆盖")
				}
				value, err := readScalar[bool](ctx, item, raw)
				edit.Mask = &value
				return err
			case "maskType":
				if derived {
					return errors.New("FIG 实例派生记录包含蒙版类型")
				}
				value, err := readEnum(ctx, item, raw)
				edit.MaskType = &value
				return err
			case "componentPropAssignments":
				if derived {
					return errors.New("FIG 实例派生记录包含组件属性赋值")
				}
				value, err := item.DecodeValue(ctx, raw, 65_536)
				assignments, _ := value.([]any)
				edit.ComponentAssignments = append(edit.ComponentAssignments, assignments...)
				return err
			case "stackMode", "stackPrimarySizing", "stackCounterSizing", "stackPrimaryAlignItems", "stackCounterAlignItems", "stackCounterAlignContent", "stackChildAlignSelf", "stackPositioning":
				if derived {
					return fmt.Errorf("FIG 实例派生记录包含布局字段 %q", item.Name)
				}
				value, err := readEnum(ctx, item, raw)
				if err != nil {
					return err
				}
				switch item.Name {
				case "stackMode":
					edit.StackMode = value
				case "stackPrimarySizing":
					edit.StackPrimarySizing = value
				case "stackCounterSizing":
					edit.StackCounterSizing = value
				case "stackPrimaryAlignItems":
					edit.StackPrimaryAlign = value
				case "stackCounterAlignItems":
					edit.StackCounterAlign = value
				case "stackCounterAlignContent":
					edit.StackAlignContent = value
				case "stackChildAlignSelf":
					edit.StackChildAlign = value
				case "stackPositioning":
					edit.StackPositioning = value
				}
				return nil
			case "stackSpacing", "stackCounterSpacing", "stackHorizontalPadding", "stackVerticalPadding", "stackPaddingRight",
				"stackPaddingBottom", "stackChildPrimaryGrow":
				value, err := readScalar[float32](ctx, item, raw)
				if err != nil {
					return err
				}
				if !finite(value) {
					return fmt.Errorf("实例布局字段 %q 数值无效", item.Name)
				}
				if edit.StackDistances == nil {
					edit.StackDistances = make(map[string]float32)
				}
				edit.StackDistances[item.Name] = value
				return nil
			case "cornerRadius", "cornerSmoothing", "rectangleTopLeftCornerRadius", "rectangleTopRightCornerRadius",
				"rectangleBottomRightCornerRadius", "rectangleBottomLeftCornerRadius":
				value, err := readScalar[float32](ctx, item, raw)
				switch item.Name {
				case "cornerRadius":
					edit.CornerRadius = &value
				case "cornerSmoothing":
					edit.CornerSmoothing = &value
				default:
					index := map[string]int{"rectangleTopLeftCornerRadius": 0, "rectangleTopRightCornerRadius": 1,
						"rectangleBottomRightCornerRadius": 2, "rectangleBottomLeftCornerRadius": 3}
					edit.CornerRadii[index[item.Name]] = &value
				}
				return err
			case "rectangleCornerRadiiIndependent":
				if derived {
					return fmt.Errorf("FIG 实例派生记录包含圆角字段 %q", item.Name)
				}
				value, err := readScalar[bool](ctx, item, raw)
				edit.SeparateCorners = &value
				return err
			case "pluginData":
				if derived {
					return errors.New("FIG 实例派生记录包含插件数据")
				}
				edit.PluginData = make([]PluginDataEntry, 0)
				return VisitPluginData(ctx, item, raw, func(entry PluginDataEntry) error {
					if len(edit.PluginData) >= 1024 {
						return kiwi.ErrLimit
					}
					edit.PluginData = append(edit.PluginData, entry)
					return nil
				})
			case "pluginRelaunchData", "exportSettings":
				if derived {
					return fmt.Errorf("FIG 实例派生记录包含字段 %q", item.Name)
				}
				value, err := item.DecodeValue(ctx, raw, 65_536)
				rows, _ := value.([]any)
				if item.Name == "exportSettings" {
					edit.ExportSettings = rows
				} else {
					edit.PluginRelaunch = rows
				}
				return err
			case "variableModeBySetMap":
				if derived {
					return errors.New("FIG 实例派生记录包含变量模式声明")
				}
				modes, err := readVariableModeSelections(ctx, item, raw)
				edit.VariableModes = modes
				return err
			case "transitionType", "transitionInfo", "prototypeInteractions":
				if derived {
					return fmt.Errorf("FIG 实例派生记录包含原型字段 %q", item.Name)
				}
				value, err := item.DecodeValue(ctx, raw, 65_536)
				if err != nil {
					return err
				}
				if edit.Prototype == nil {
					edit.Prototype = make(map[string]any)
				}
				edit.Prototype[item.Name] = value
				return nil
			case "minSize", "maxSize", "targetAspectRatio", "autoRename", "stackReverseZIndex", "layoutGrids", "exportBackgroundDisabled", "lockMode",
				"gridColumnGap", "gridRowGap", "gridColumnsSizing", "gridRowsSizing", "listSpacing", "paragraphIndent", "paragraphSpacing", "maxLines":
				value, err := item.DecodeValue(ctx, raw, 65_536)
				if err != nil {
					return err
				}
				if edit.Presentation == nil {
					edit.Presentation = make(map[string]any)
				}
				edit.Presentation[item.Name] = value
				return nil
			case "transform":
				value, err := readMatrix(ctx, item, raw)
				for _, coordinate := range value {
					if !finite(coordinate) {
						return errors.New("FIG 实例局部变换无效")
					}
				}
				edit.Transform = &value
				return err
			case "size":
				var size Node
				err := readSize(ctx, &size, item, raw)
				if !finite(size.Width) || !finite(size.Height) || size.Width < 0 || size.Height < 0 {
					return errors.New("FIG 实例局部尺寸无效")
				}
				edit.Size = &[2]float32{size.Width, size.Height}
				return err
			case "textData", "derivedTextData", "hyperlink", "parameterConsumptionMap", "variableConsumptionMap":
				value, err := item.DecodeValue(ctx, raw, 65_536)
				if err != nil {
					return err
				}
				fields, _ := value.(map[string]any)
				switch item.Name {
				case "textData":
					edit.TextData = fields
				case "derivedTextData":
					edit.TextMetrics = fields
				case "hyperlink":
					if derived {
						return errors.New("FIG 实例派生记录包含超链接覆盖")
					}
					edit.Hyperlink = fields
				case "parameterConsumptionMap":
					parameters = fields
				case "variableConsumptionMap":
					consumption = fields
				}
				return nil
			case "fillGeometry", "strokeGeometry":
				if !derived {
					return fmt.Errorf("FIG 实例覆盖包含显式路径字段 %q", item.Name)
				}
				paths, err := d.readGeometry(ctx, item, raw)
				if item.Name == "fillGeometry" {
					edit.FillGeometry = paths
				} else {
					edit.StrokeGeometry = paths
				}
				return err
			case "vectorData":
				if !derived {
					return errors.New("FIG 实例覆盖包含显式矢量网络")
				}
				network, err := d.readVectorData(ctx, item, raw, VectorPoint{}, false)
				edit.VectorNetwork = network
				return err
			case "fillPaints", "strokePaints":
				if derived {
					return fmt.Errorf("FIG 实例派生记录包含颜料字段 %q", item.Name)
				}
				paints, err := readPaints(ctx, item, raw)
				if item.Name == "fillPaints" {
					edit.FillPaints = paints
					fillPaint = true
				} else {
					edit.StrokePaints = paints
					strokePaint = true
				}
				return err
			case "styleIdForFill", "styleIdForStrokeFill", "styleIdForEffect":
				if derived {
					return fmt.Errorf("FIG 实例派生记录包含样式字段 %q", item.Name)
				}
				value, err := item.DecodeValue(ctx, raw, 1024)
				fields, _ := value.(map[string]any)
				switch item.Name {
				case "styleIdForFill":
					edit.FillStyle = fields
					fillStyle = true
				case "styleIdForStrokeFill":
					edit.StrokeStyle = fields
					strokeStyle = true
				case "styleIdForEffect":
					edit.EffectStyle = fields
				}
				return err
			case "effects":
				value, err := item.DecodeValue(ctx, raw, 65_536)
				edit.Effects, _ = value.([]any)
				return err
			case "proportionsConstrained":
				return nil // 该编辑标志留在原始记录中。
			case "strokeAlign", "strokeCap", "strokeJoin":
				if derived {
					return fmt.Errorf("FIG 实例派生记录包含描边字段 %q", item.Name)
				}
				value, err := readEnum(ctx, item, raw)
				switch item.Name {
				case "strokeAlign":
					if value != "INSIDE" && value != "OUTSIDE" {
						value = "CENTER"
					}
					edit.StrokeAlign = &value
				case "strokeCap":
					edit.StrokeCap = &value
				case "strokeJoin":
					edit.StrokeJoin = &value
				}
				return err
			case "strokeWeight", "miterLimit":
				weight, err := readScalar[float32](ctx, item, raw)
				if item.Name == "strokeWeight" {
					edit.StrokeWeight = &weight
				} else {
					edit.StrokeMiterLimit = &weight
				}
				return err
			case "dashPattern":
				value, err := item.DecodeValue(ctx, raw, 65_536)
				if err != nil {
					return err
				}
				edit.DashPattern, _ = value.([]any)
				for _, dash := range edit.DashPattern {
					if size, ok := dash.(float32); !ok || !finite(size) || size < 0 {
						return errors.New("FIG 实例描边线型含无效尺寸")
					}
				}
				return nil
			case "borderTopWeight", "borderRightWeight", "borderBottomWeight", "borderLeftWeight":
				weight, err := readScalar[float32](ctx, item, raw)
				index := map[string]int{"borderTopWeight": 0, "borderRightWeight": 1, "borderBottomWeight": 2, "borderLeftWeight": 3}
				edit.BorderWidths[index[item.Name]] = &weight
				return err
			case "borderStrokeWeightsIndependent":
				if derived {
					return fmt.Errorf("FIG 实例派生记录包含边框字段 %q", item.Name)
				}
				separate, err := readScalar[bool](ctx, item, raw)
				edit.SeparateBorder = &separate
				return err
			default:
				if IsFontFeatureField(item.Name) {
					if fonts == nil {
						fonts = make(map[string]map[string]kiwi.EncodedField)
					}
					if fonts[key] == nil {
						fonts[key] = make(map[string]kiwi.EncodedField)
					}
					fonts[key][item.Name] = kiwi.EncodedField{Field: item, Data: raw}
					return nil
				}
				return fmt.Errorf("FIG 实例覆盖包含未支持的字段 %q", item.Name)
			}
		}
		for _, encoded := range fields {
			if err := apply(encoded.Field, encoded.Data); err != nil {
				return fmt.Errorf("%s 路径 %s 的字段 %q: %w", field.Name, key, encoded.Field.Name, err)
			}
		}
		// 同行的样式决定颜料，后续写入的显式颜料覆盖其值而仍保留样式引用。
		if fillPaint || fillStyle {
			edit.FillAfterStyle = fillPaint && !fillStyle && edit.FillStyle != nil
		}
		if strokePaint || strokeStyle {
			edit.StrokeAfterStyle = strokePaint && !strokeStyle && edit.StrokeStyle != nil
		}
		if fillStyle {
			edit.FillStyleOnly = !fillPaint
		}
		if strokeStyle {
			edit.StrokeStyleOnly = !strokePaint
		}
		if parameters != nil || consumption != nil {
			if edit.Parameters == nil && edit.Consumption == nil {
				edit.Parameters, edit.Consumption = parameters, consumption
			} else {
				if bindings == nil {
					bindings = make(map[string]*instanceBindingMerge)
				}
				merged := bindings[key]
				if merged == nil {
					merged = &instanceBindingMerge{positions: make(map[string]int)}
					if err := merged.appendSources(edit.Consumption, edit.Parameters); err != nil {
						return err
					}
					bindings[key] = merged
				}
				if err := merged.appendSources(consumption, parameters); err != nil {
					return err
				}
				edit.Parameters, edit.Consumption = map[string]any{"entries": merged.entries}, nil
			}
		}
		result[key] = edit
		return nil
	})
	if err != nil {
		return err
	}
	for key, encoded := range fonts {
		edit := result[key]
		fields = fields[:0]
		for name, field := range encoded {
			fields = append(fields, field)
			edit.FontFeatureTags = append(edit.FontFeatureTags, fontFeatureTags(name)...)
		}
		slices.Sort(edit.FontFeatureTags)
		edit.FontFeatureTags = slices.Compact(edit.FontFeatureTags)
		edit.FontFeatures, err = readFontFeatures(ctx, fields)
		if err != nil {
			return err
		}
		if edit.FontFeatures == nil {
			edit.FontFeatures = []FontFeature{}
		}
		result[key] = edit
	}
	return nil
}

type instanceBindingMerge struct {
	entries   []any
	positions map[string]int
}

func (m *instanceBindingMerge) appendSources(sources ...map[string]any) error {
	for _, source := range sources {
		list, _ := source["entries"].([]any)
		for _, item := range list {
			entry, _ := item.(map[string]any)
			name, _ := entry["variableField"].(string)
			if position, found := m.positions[name]; found && name != "" {
				m.entries[position] = item
				continue
			}
			if len(m.entries) >= 65_536 {
				return kiwi.ErrLimit
			}
			m.positions[name] = len(m.entries)
			m.entries = append(m.entries, item)
		}
	}
	return nil
}

func readInstancePath(ctx context.Context, field *kiwi.Field, raw []byte) ([]ID, error) {
	var path []ID
	err := visitRecord(ctx, field, raw, func(list *kiwi.Field, raw []byte) error {
		if list.Name != "guids" {
			return fmt.Errorf("FIG 实例路径含有未知字段 %q", list.Name)
		}
		return list.VisitRecords(ctx, raw, func(def *kiwi.Definition, raw []byte) error {
			if len(path) >= 256 {
				return kiwi.ErrLimit
			}
			id, err := readGUID(ctx, def, raw)
			path = append(path, id)
			return err
		})
	})
	return path, err
}
