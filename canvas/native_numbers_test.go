package canvas

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"testing"
)

func TestToolNumberInputs(t *testing.T) {
	var input struct {
		ID      string
		Opacity float32
		Width   float64
		Index   int
		Dashes  []float32
	}
	if err := readNativeArgs(jsontext.Value(`{"ID":"001","Opacity":"0.5","Width":" 1e3 ","Index":"0x10","Dashes":["1",2,"0b11"]}`), &input); err != nil {
		t.Fatal(err)
	}
	if input.ID != "001" || input.Opacity != .5 || input.Width != 1000 || input.Index != 16 || input.Dashes[2] != 3 {
		t.Fatalf("工具数值或图层 ID 不符: %+v", input)
	}
	for _, data := range []string{`{"Opacity":"Infinity"}`, `{"Opacity":" "}`, `{"Index":"1.5"}`, `{"Opacity":"0x1p2"}`, `{"Width":"12_3"}`, `{"Unknown":"12"}`} {
		if err := readNativeArgs(jsontext.Value(data), &input); err == nil {
			t.Fatalf("意外接受 %s", data)
		}
	}
}

func TestCalculatorWorkerArguments(t *testing.T) {
	for expression, want := range map[string]float64{"-2**2": 4, "-(2**2)": -4, "2**-3": .125, "round(0.49999999999999994)": 0, "round(-1.5)": -1} {
		result := calculateExpression(expression)
		if result.Result == nil || *result.Result != want {
			t.Fatalf("%s: %+v", expression, result)
		}
	}
	reply, err := nativeCalculate(jsontext.Value(`{"expr":"[1, \"2+2\"]"}`))
	if err != nil {
		t.Fatal(err)
	}
	var result arithmeticResult
	if err := json.Unmarshal([]byte(reply.Text), &result); err != nil || result.Error == "" || result.Expr == "" {
		t.Fatalf("数组类型错误未按计算结果返回: %s / %v", reply.Text, err)
	}
}
