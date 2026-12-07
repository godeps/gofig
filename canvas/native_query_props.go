package canvas

import figcodec "github.com/godeps/gofig/codec"

func (s *nativeSession) appendQueryProperties(info *nativeNodeInfo, node figcodec.Node, styles *figcodec.StyleResolver, props map[string]any) error {
	if info.Kind == "TEXT" {
		// 有绑定的普通文字已由布局视图合成，其余文字直接读取共享样式。
		if node.Kind != "TEXT" || node.Internal || !node.HasPropertyVariables() {
			var err error
			node, err = styles.TextNode(s.ctx, node)
			if err != nil {
				return err
			}
		}
		info.Characters = node.Text
		props["fontFamily"], props["fontSize"] = node.FontFamily, node.FontSize
		props["fontWeight"], props["italic"] = figcodec.RecordedFontFace(node.FontFamily, node.FontStyle, nil)
		info.TextCase = node.TextFormat.Case
		if info.TextCase == "ORIGINAL" {
			info.TextCase = ""
		}
		delete(props, "letterSpacing")
		if node.LetterSpacing.Value != 0 {
			props["letterSpacing"] = node.LetterSpacing
		}
		delete(props, "lineHeight")
		lineHeight, err := s.doc.QueryLineHeight(s.ctx, node)
		if err != nil {
			return err
		}
		if lineHeight.Unit == "PIXELS" || lineHeight.Unit == "PERCENT" {
			props["lineHeight"] = lineHeight
		}
	}
	effects, err := styles.QueryEffects(s.ctx, node.ID)
	if err != nil {
		return err
	}
	if len(effects) != 0 {
		props["effects"] = effects
	}
	if err := s.doc.QueryComponentProperties(s.ctx, node, props); err != nil {
		return err
	}
	bindings, err := styles.QueryVariableBindings(s.ctx, node)
	if err != nil {
		return err
	}
	if len(bindings) != 0 {
		props["boundVariables"] = bindings
	}
	return nil
}
