package canvas

import (
	"reflect"
	"strings"
	"testing"

	"encoding/json/jsontext"

	figcodec "github.com/godeps/gofig/codec"
)

func TestNativeGetJSXEffectiveSavedOccurrence(t *testing.T) {
	const owner = "1:3471"
	const target = owner + "/1:37"
	s := &nativeSession{ctx: t.Context(), spec: Spec{
		InputPath: "../testdata/fixtures/gold-preview.fig", SelectionIDs: []string{owner},
	}, backend: Native{Font: "DejaVu Sans"}}
	if err := s.openDocument(); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.selectPage(); err != nil {
		t.Fatal(err)
	}
	read := func(id string) designElement {
		t.Helper()
		reply := readNativeJSXTest(t, s, id)
		element, err := parseDesignJSX(reply.JSX)
		if err != nil || reply.ID != id {
			t.Fatalf("有效层身份或 JSX 错误: %+v / %v", reply, err)
		}
		return element
	}
	a := read(target)
	if a.tag != "Vector" || a.props["paths"] == nil {
		t.Fatalf("原稿的实例路径不含有效矢量: %+v", a)
	}
	if _, err := s.tool("update_node", jsontext.Value(`{"id":"`+target+`","name":"Painted & <placed>","opacity":0.45}`)); err != nil {
		t.Fatal(err)
	}
	s.doc, s.layout = writeReopenNativeJSXTest(t, s.doc), nil
	result := read(target)
	if result.props["name"] != "Painted & <placed>" || result.props["opacity"] != 0.45 || !reflect.DeepEqual(result.props["paths"], a.props["paths"]) {
		t.Fatalf("重开后导出没有使用有效覆盖: %+v", result)
	}
	masterID, _ := figcodec.ParseID("1:37")
	master, _ := s.doc.Node(masterID)
	if master.Name == result.props["name"] || master.Opacity == float32(0.45) {
		t.Fatalf("导出混淆了实例后代和源图层: %+v / %+v", result, master)
	}
	instance := readNativeJSXTest(t, s, owner)
	if !strings.Contains(instance.JSX, `of="1:36"`) || len(instance.Warnings) == 0 {
		t.Fatalf("实例根的链接或不可重导入覆盖诊断丢失: %+v", instance)
	}
	if _, err := s.tool("get_jsx", jsontext.Value(`{"id":"1:1688/1:37"}`)); err == nil {
		t.Fatal("导出接受了选区外的实例后代")
	}
	s.spec.SelectionIDs, s.selection = nil, nil
	clone := renderInlineTest(t, s, map[string]string{"jsx": instance.JSX})
	reimported, _ := s.doc.Node(clone)
	if reimported.MainSymbol.String() != "1:36" {
		t.Fatalf("重导入原稿实例时改变了主组件: %s", reimported.MainSymbol)
	}

}
