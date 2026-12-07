package codec

import "testing"

func TestSlotsFixtureIndexesBackingFramesOutsideCanvasLayers(t *testing.T) {
	document, err := OpenDocument(t.Context(), openFixture(t, "slots"))
	if err != nil {
		t.Fatal(err)
	}
	contentID := ID{Session: 14, Local: 42}
	content, found := document.Node(contentID)
	if !found || !content.IsSlotContent || content.Parent != (ID{Local: 2}) {
		t.Fatalf("插槽内容框身份不符: %+v", content)
	}
	internal, found := document.Node(ID{Local: 2})
	if !found {
		t.Fatal("缺少内部画布")
	}
	for _, childID := range internal.Children {
		child, _ := document.Node(childID)
		if child.IsSlotContent {
			t.Fatalf("内部内容框 %s 泄漏为画布子层", childID)
		}
	}
}

func TestSlotsFixtureReadsDefaultAndAssignedContent(t *testing.T) {
	document, err := OpenDocument(t.Context(), openFixture(t, "slots"))
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name       string
		instance   ID
		definition ID
		property   ID
		content    *ID
		assigned   bool
	}{
		{
			name:       "default",
			instance:   ID{Session: 14, Local: 35},
			definition: ID{Session: 14, Local: 15},
			property:   ID{Session: 14, Local: 0},
		},
		{
			name:       "assigned",
			instance:   ID{Session: 14, Local: 38},
			definition: ID{Session: 14, Local: 15},
			property:   ID{Session: 14, Local: 0},
			content:    idPointer(ID{Session: 14, Local: 42}),
			assigned:   true,
		},
		{
			name:       "empty",
			instance:   ID{Session: 14, Local: 62},
			definition: ID{Session: 14, Local: 18},
			property:   ID{Session: 14, Local: 1},
			content:    idPointer(ID{Session: 14, Local: 67}),
			assigned:   true,
		},
		{
			name:       "reset",
			instance:   ID{Session: 14, Local: 69},
			definition: ID{Session: 14, Local: 18},
			property:   ID{Session: 14, Local: 1},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			bindings, err := document.InstancePropertyBindings(
				t.Context(),
				test.instance,
				test.definition,
				nil,
			)
			if err != nil {
				t.Fatal(err)
			}
			value := bindings[test.property]
			if !value.Slot || value.Assigned != test.assigned || !sameOptionalID(value.SlotContent, test.content) {
				t.Fatalf("插槽值不符: %+v", value)
			}
		})
	}
}

func idPointer(id ID) *ID { return &id }

func sameOptionalID(left, right *ID) bool {
	if left == nil || right == nil {
		return left == nil && right == nil
	}
	return *left == *right
}
