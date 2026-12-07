//go:build gofig_native && cgo

package canvas

import (
	"encoding/json/v2"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	figrender "github.com/godeps/gofig/render"
)

func TestNativeHangingListWorkerRoundTrip(t *testing.T) {
	font, err := filepath.Abs("../testdata/fonts/InterVariable.ttf")
	if err != nil {
		t.Fatal(err)
	}
	renderer, err := figrender.NewRenderer([]string{font})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(renderer.Close)
	worker, _, _, _ := startCanvasFixture(t, Native{Renderer: renderer, Font: "Inter"}, 1)
	open := func(t *testing.T, input string) (Session, string) {
		t.Helper()
		out := t.TempDir()
		s, _, err := worker.Open(t.Context(), Spec{RunID: "hanging-list", OutputDir: out, InputPath: input, MaxSteps: 12})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(s.Close)
		return s, out
	}
	tool := func(t *testing.T, s Session, name string, args map[string]any) Reply {
		t.Helper()
		data, err := json.Marshal(args)
		if err != nil {
			t.Fatal(err)
		}
		return nativeCall(t, s, Command{Action: "tool", Name: name, Args: data})
	}
	s, out := open(t, "")
	rendered := tool(t, s, "render", map[string]any{"jsx": `<Frame w={540} h={416} bg="#ffffff">
		<Text name="Fixed" x={64} y={24} w={154} h={142} textAutoResize="none" font="Inter" size={18} lineHeight={24} paragraphSpacing={10} listSpacing={4} hangingList>
			<Paragraph list="ordered"><Span color="#b21e35">P</Span>ack light</Paragraph>
			<Paragraph list="ordered" level={2} listSpacing={7}>Take the winding path past the small bridge</Paragraph>
			<Paragraph indent={18}>Refill at the spring</Paragraph>
			<Paragraph list="unordered">Watch the weather</Paragraph>
		</Text>
		<Text name="Auto width" x={310} y={31} textAutoResize="width" size={18} lineHeight={24} listSpacing={3} hangingList>
			<Paragraph list="unordered"><Span color="#165cc4">M</Span>ap</Paragraph>
			<Paragraph list="unordered" level={2}>North ridge</Paragraph>
			<Paragraph list="unordered" level={3}>Lookout</Paragraph>
		</Text>
		<Text name="Auto height" x={310} y={202} w={140} textAutoResize="height" size={18} lineHeight={24} listSpacing={5} hangingList>
			<Paragraph list="ordered">Follow the creek to the lower campsite</Paragraph>
			<Paragraph list="ordered" level={2}>Turn left</Paragraph>
		</Text>
		<Text name="Frame edge" x={0} y={350} w={180} h={61} textAutoResize="none" size={18} lineHeight={24} hangingList>
			<Paragraph list="unordered">Level one</Paragraph>
			<Paragraph list="unordered" level={2}><Span color="#165cc4">L</Span>evel two</Paragraph>
		</Text>
	</Frame>`})
	var created struct {
		IDs []string `json:"ids"`
	}
	if err := json.Unmarshal([]byte(rendered.Text), &created); err != nil || len(created.IDs) != 1 {
		t.Fatalf("render: %s / %v", rendered.Text, err)
	}
	root := created.IDs[0]
	check := func(session Session) [3]string {
		t.Helper()
		info := tool(t, session, "get_node", map[string]any{"id": root, "depth": 1})
		var frame nativeNodeInfo
		if err := json.Unmarshal([]byte(info.Text), &frame); err != nil || len(frame.Children) != 4 {
			t.Fatalf("get_node: %s / %v", info.Text, err)
		}
		for i, want := range [][4]float32{{64, 24, 154, 142}, {310, 31, 122, 78}, {310, 202, 140, 101}, {0, 350, 180, 61}} {
			n := frame.Children[i]
			if got := [4]float32{n.X, n.Y, n.Width, n.Height}; got != want {
				t.Fatalf("%s 的位置和尺寸 = %v，期望 %v", n.Name, got, want)
			}
		}
		source := tool(t, session, "get_jsx", map[string]any{"id": root})
		var jsx nativeJSXReply
		if err := json.Unmarshal([]byte(source.Text), &jsx); err != nil {
			t.Fatal(err)
		}
		if strings.Count(jsx.JSX, "hangingList={true}") != 4 || !strings.Contains(jsx.JSX, `<Paragraph level={2} list="ordered" listSpacing={7}>`) {
			t.Fatalf("重新导出的 JSX 缺少悬挂列表或层级：%s", jsx.JSX)
		}
		preview := nativeCall(t, session, Command{Action: "preview"})
		pixels := decodeOccurrenceExport(t, preview, "PNG")
		if got := pixels.Bounds().Size(); got != image.Pt(540, 416) {
			t.Fatalf("画板预览尺寸 = %v", got)
		}
		for _, marker := range []struct {
			window, want image.Rectangle
		}{
			{image.Rect(35, 25, 64, 50), image.Rect(43, 30, 57, 43)}, // 1.
			{image.Rect(64, 51, 91, 78), image.Rect(71, 61, 84, 71)}, // a.
			{image.Rect(280, 32, 310, 58), image.Rect(294, 42, 299, 48)},
			{image.Rect(310, 59, 337, 85), image.Rect(321, 69, 326, 75)},
			{image.Rect(337, 86, 364, 112), image.Rect(348, 96, 353, 102)},
			{image.Rect(0, 351, 1, 370), image.Rectangle{}}, // 第一级标记在画板左边缘之外。
			{image.Rect(1, 374, 27, 402), image.Rect(11, 385, 16, 391)},
		} {
			var ink image.Rectangle
			for y := marker.window.Min.Y; y < marker.window.Max.Y; y++ {
				for x := marker.window.Min.X; x < marker.window.Max.X; x++ {
					pixel := color.NRGBAModel.Convert(pixels.At(x, y)).(color.NRGBA)
					if min(pixel.R, pixel.G, pixel.B) < 180 {
						ink = ink.Union(image.Rect(x, y, x+1, y+1))
					}
				}
			}
			if ink != marker.want {
				t.Errorf("标记窗口 %v 的可见边界 = %v，期望 %v", marker.window, ink, marker.want)
			}
		}
		export := tool(t, session, "export_image", map[string]any{"ids": []string{root}})
		fixed := tool(t, session, "export_image", map[string]any{"ids": []string{frame.Children[0].ID}})
		fixedPixels := decodeOccurrenceExport(t, fixed, "PNG")
		if got := fixedPixels.Bounds().Size(); got != image.Pt(154, 240) {
			t.Fatalf("固定文字单选导出尺寸 = %v", got)
		}
		return [3]string{preview.Image.Base64, export.Image.Base64, fixed.Image.Base64}
	}
	before := check(s)
	final := nativeCall(t, s, Command{Action: "finalize"})
	if final.Output.Path == "" || final.Preview.Path == "" {
		t.Fatalf("finalize 未保存 FIG 和预览：%+v", final)
	}
	s.Close()
	path := filepath.Join(out, final.Output.Path)
	if info, err := os.Stat(path); err != nil || info.Size() != final.Output.Size {
		t.Fatalf("FIG 产物无法读取或大小不符：%v / %v", info, err)
	}
	reopened, _ := open(t, path)
	if after := check(reopened); after != before {
		t.Fatal("重开后画板预览或栅格导出发生变化")
	}
	reopened.Close()

	t.Run("justified mixed line heights", func(t *testing.T) {
		ref, err := os.Open("testdata/justified-list.png")
		if err != nil {
			t.Fatal(err)
		}
		defer ref.Close()
		// Exported at 1x by the released worker from this same editable JSX.
		want, err := png.Decode(ref)
		if err != nil {
			t.Fatal(err)
		}
		s, out := open(t, "")
		reply := tool(t, s, "render", map[string]any{"jsx": `<Frame name="Mixed" w={180} h={230} bg="#fff"><Text x={20} w={110} textAutoResize="height" textAlign="justified" hangingList><Paragraph list="unordered"><Span lineHeight={18}>Warm trail words </Span><Span lineHeight={37}>past the creek in the deep canyon</Span></Paragraph><Paragraph list="unordered">Next</Paragraph></Text></Frame>`})
		var created struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal([]byte(reply.Text), &created); err != nil || created.ID == "" {
			t.Fatalf("render returned %s: %v", reply.Text, err)
		}
		check := func(session Session) {
			t.Helper()
			reply := tool(t, session, "export_image", map[string]any{"ids": []string{created.ID}})
			got := decodeOccurrenceExport(t, reply, "PNG")
			if got.Bounds() != want.Bounds() {
				t.Fatalf("export dimensions %v, want %v", got.Bounds(), want.Bounds())
			}
			sum, peak := affinePixelError(got, want, want.Bounds().Min)
			t.Logf("published list RGBA difference: sum %d, peak %d", sum, peak)
			if peak > 1 {
				t.Fatalf("justified list export differs from published layout: sum %d, peak %d", sum, peak)
			}
			nativeCall(t, session, Command{Action: "preview"})
		}
		check(s)
		saved := nativeCall(t, s, Command{Action: "finalize"})
		s.Close()
		reopened, _ := open(t, filepath.Join(out, saved.Output.Path))
		check(reopened)
	})

	t.Run("行预算与段内混合行高", func(t *testing.T) {
		s, out := open(t, "")
		created := tool(t, s, "render", map[string]any{"jsx": `<Frame w={460} h={230} bg="#fff">
			<Text name="First wrap" x={20} w={100} h={40} textAutoResize="none" maxLines={1} hangingList>
				<Paragraph list="unordered">One wraps at this narrow width</Paragraph><Paragraph list="unordered">Two</Paragraph>
			</Text>
			<Text name="Mixed" x={168} w={110} textAutoResize="height" hangingList>
				<Paragraph list="unordered"><Span lineHeight={18}>Warm trail words </Span><Span lineHeight={37}>past the creek in the deep canyon</Span></Paragraph>
				<Paragraph list="unordered">Next</Paragraph>
			</Text>
			<Text name="Remaining" x={322} w={118} h={70} textAutoResize="none" maxLines={2} hangingList listSpacing={7}>
				<Paragraph list="unordered">First</Paragraph><Paragraph list="unordered">Second wraps at this narrow width indeed</Paragraph><Paragraph list="unordered">Third</Paragraph>
			</Text>
			<Text name="Exact boundary" x={20} y={70} w={118} h={60} textAutoResize="none" maxLines={1} hangingList>
				<Paragraph list="ordered">First</Paragraph><Paragraph list="ordered">Second</Paragraph>
			</Text>
			<Text name="Fixed height" x={322} y={80} w={118} h={44} textAutoResize="none" truncate hangingList lineHeight={20} listSpacing={4}>
				<Paragraph list="unordered">First</Paragraph><Paragraph list="unordered">Second wraps at this narrow width indeed</Paragraph><Paragraph list="unordered">Third</Paragraph>
			</Text>
			<Text name="Shorter than first row" x={322} y={150} w={100} h={7} textAutoResize="none" truncate hangingList>
				<Paragraph list="unordered">One wraps at this narrow width</Paragraph><Paragraph list="unordered">Two</Paragraph>
			</Text>
			<Text name="Two wrapped rows" x={20} y={140} w={104} h={70} textAutoResize="none" maxLines={2} hangingList>
				<Paragraph list="unordered">One wraps at this narrow width before the end</Paragraph><Paragraph list="unordered">Second</Paragraph>
			</Text>
		</Frame>`})
		var result struct {
			IDs []string `json:"ids"`
		}
		if err := json.Unmarshal([]byte(created.Text), &result); err != nil || len(result.IDs) != 1 {
			t.Fatalf("render: %s / %v", created.Text, err)
		}
		id := result.IDs[0]
		check := func(session Session) [2]string {
			t.Helper()
			info := tool(t, session, "get_node", map[string]any{"id": id, "depth": 1})
			var frame nativeNodeInfo
			if err := json.Unmarshal([]byte(info.Text), &frame); err != nil || len(frame.Children) != 7 {
				t.Fatalf("get_node: %s / %v", info.Text, err)
			}
			if got := frame.Children[1].Height; got != 146 {
				t.Fatalf("混合行高的自动高度 = %g，期望 146", got)
			}
			source := tool(t, session, "get_jsx", map[string]any{"id": id})
			for _, fragment := range []string{"Third", "Two", "maxLines={2}", "lineHeight={18}", "lineHeight={37}"} {
				if !strings.Contains(source.Text, fragment) {
					t.Errorf("导出的 JSX 缺少编辑字段 %q", fragment)
				}
			}
			preview := nativeCall(t, session, Command{Action: "preview"})
			pixels := decodeOccurrenceExport(t, preview, "PNG")
			for _, window := range []struct {
				name   string
				bounds image.Rectangle
				rows   [][2]int
			}{
				{"首段省略号", image.Rect(103, 0, 120, 40), [][2]int{{12, 13}}},
				{"剩余预算与段间距", image.Rect(300, 0, 455, 70), [][2]int{{3, 13}, {27, 40}}},
				{"恰好在段末截断", image.Rect(0, 70, 147, 130), [][2]int{{73, 83}}},
				{"同段消耗两行预算", image.Rect(0, 140, 147, 225), [][2]int{{143, 156}, {160, 170}}},
				{"按固定高度截断", image.Rect(300, 80, 455, 140), [][2]int{{84, 94}, {108, 121}}},
				{"高度不足时保留首行", image.Rect(300, 150, 455, 205), [][2]int{{153, 166}}},
				{"段内行高与下一段基线", image.Rect(150, 0, 282, 230), [][2]int{{3, 13}, {41, 54}, {78, 88}, {115, 128}, {132, 142}}},
			} {
				var rows [][2]int
				for y := window.bounds.Min.Y; y < window.bounds.Max.Y; y++ {
					for x := window.bounds.Min.X; x < window.bounds.Max.X; x++ {
						sample := color.NRGBAModel.Convert(pixels.At(x, y)).(color.NRGBA)
						if min(sample.R, sample.G, sample.B) >= 180 {
							continue
						}
						if len(rows) > 0 && rows[len(rows)-1][1]+1 == y {
							rows[len(rows)-1][1] = y
						} else {
							rows = append(rows, [2]int{y, y})
						}
						break
					}
				}
				if !slices.Equal(rows, window.rows) {
					t.Errorf("%s 的可见行 = %v，期望 %v", window.name, rows, window.rows)
				}
			}
			export := tool(t, session, "export_image", map[string]any{"ids": []string{id}, "scale": 3})
			return [2]string{preview.Image.Base64, export.Image.Base64}
		}
		before := check(s)
		final := nativeCall(t, s, Command{Action: "finalize"})
		if final.Output.Path == "" || final.Preview.Path == "" {
			t.Fatalf("finalize 未保存 FIG 和预览：%+v", final)
		}
		s.Close()
		reopened, _ := open(t, filepath.Join(out, final.Output.Path))
		if after := check(reopened); after != before {
			t.Fatal("重开后截断列表或混合行高的像素发生变化")
		}
	})
}
