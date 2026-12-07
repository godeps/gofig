package canvas

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"io"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
)

func TestNativeSelectedOccurrenceRoundTrip(t *testing.T) {
	testNativeSelectedOccurrenceRoundTrip(t, Native{Font: "DejaVu Sans"})
}

func testNativeSelectedOccurrenceRoundTrip(t *testing.T, backend Native) {
	const owner = "1:3471"
	const source = "1:37"
	const target = owner + "/" + source
	dir := t.TempDir()
	open := func(path string) *nativeSession {
		t.Helper()
		spec := Spec{InputPath: path, OutputDir: dir, SelectionIDs: []string{owner}, MaxSteps: 4}
		if backend.Renderer != nil {
			session, _, err := backend.Open(t.Context(), spec)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(session.Close)
			return session.(*nativeSession)
		}
		s := &nativeSession{ctx: t.Context(), backend: backend, spec: spec}
		t.Cleanup(s.Close)
		if _, err := s.start(); err != nil {
			t.Fatal(err)
		}
		return s
	}
	command := func(s *nativeSession, cmd Command) Reply {
		t.Helper()
		reply, err := s.Do(cmd)
		if err != nil || reply.Error != "" {
			t.Fatalf("%s %s: %s / %v", cmd.Action, cmd.Name, reply.Error, err)
		}
		return reply
	}
	read := func(s *nativeSession, tool, args string, output any) {
		t.Helper()
		reply := command(s, Command{Action: "tool", Name: tool, Args: jsontext.Value(args)})
		if output != nil {
			if err := json.Unmarshal([]byte(reply.Text), output); err != nil {
				t.Fatal(err)
			}
		}
	}
	s := open("../testdata/fixtures/gold-preview.fig")
	var selection struct {
		Selection []nativeNodeInfo `json:"selection"`
	}
	read(s, "get_selection", "{}", &selection)
	if len(selection.Selection) != 1 || !slices.ContainsFunc(selection.Selection[0].Children, func(info nativeNodeInfo) bool {
		return info.ID == target
	}) {
		t.Fatalf("选区缺少实例后代 %s: %+v", target, selection)
	}
	args := fmt.Sprintf(`{"id":%q,"depth":0}`, target)
	var node nativeNodeInfo
	read(s, "get_node", args, &node)
	if node.ID != target || node.Kind != "VECTOR" {
		t.Fatalf("无法读取选区后代: %+v", node)
	}
	var found struct {
		Nodes []nativeNodeInfo `json:"nodes"`
	}
	read(s, "find_nodes", fmt.Sprintf(`{"name":%q,"type":"VECTOR"}`, node.Name), &found)
	if !slices.ContainsFunc(found.Nodes, func(info nativeNodeInfo) bool { return info.ID == target }) {
		t.Fatalf("搜索缺少实例后代 %s: %+v", target, found)
	}
	unchanged := make(map[string]map[string][32]byte)
	for _, id := range []string{source, "1:36", "1:1688"} {
		unchanged[id] = componentRecordFields(t, s.doc, id)
	}
	for _, id := range []string{"1:1688/1:37", owner + "/1:36"} {
		reply, err := s.Do(Command{
			Action: "tool", Name: "get_node", Args: jsontext.Value(fmt.Sprintf(`{"id":%q}`, id)),
		})
		if err != nil || reply.Error == "" {
			t.Fatalf("读取接受了越权或无效实例路径 %s: %+v / %v", id, reply, err)
		}
	}
	for _, id := range []string{source, "1:1688/1:37", owner + "/1:36"} {
		reply, err := s.Do(Command{
			Action: "tool", Name: "update_node",
			Args: jsontext.Value(fmt.Sprintf(`{"id":%q,"opacity":0.5}`, id)),
		})
		if err != nil || reply.Error == "" || s.revision != 0 {
			t.Fatalf("越权或无效实例路径 %s: %+v / %v", id, reply, err)
		}
	}
	var beforeImage string
	if backend.Renderer != nil {
		beforeImage = command(s, Command{Action: "preview"}).Image.Base64
	}
	read(s, "update_node", fmt.Sprintf(`{"id":%q,"opacity":0.5}`, target), nil)
	getOpacity := func(s *nativeSession) {
		t.Helper()
		var got map[string]any
		read(s, "get_node", args, &got)
		if got["id"] != target || got["opacity"] != .5 {
			t.Fatalf("实例后代覆盖未生效: %+v", got)
		}
	}
	getOpacity(s)
	var savedPath, afterImage string
	if backend.Renderer != nil {
		afterImage = command(s, Command{Action: "preview"}).Image.Base64
		if afterImage == beforeImage {
			t.Fatal("后代透明度覆盖未改变预览")
		}
		savedPath = command(s, Command{Action: "finalize"}).Output.Path
	} else {
		saved, err := s.writeArtifact("candidate.fig", maxFIG, func(out io.Writer) error {
			return s.doc.Write(t.Context(), out)
		})
		if err != nil {
			t.Fatal(err)
		}
		savedPath = saved.Path
	}
	reopened := open(filepath.Join(dir, savedPath))
	getOpacity(reopened)
	if backend.Renderer != nil && command(reopened, Command{Action: "preview"}).Image.Base64 != afterImage {
		t.Fatal("重新打开后丢失后代覆盖的绘制效果")
	}
	for id, original := range unchanged {
		if !reflect.DeepEqual(componentRecordFields(t, reopened.doc, id), original) {
			t.Fatalf("实例后代编辑改写了真实图层 %s", id)
		}
	}
}
