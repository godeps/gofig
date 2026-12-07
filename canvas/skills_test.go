package canvas

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"strings"
	"testing"
)

var packedSkillFixture = []Skill{{
	Name:         "packed-layout",
	Description:  "Pack content tightly",
	Instructions: "Use a 4px grid.\nKeep labels readable.",
}}

func TestCanvasSkillContract(t *testing.T) {
	t.Parallel()
	tool := loadSkillTool()
	if tool.Name != "load_skill" || tool.Description != loadSkillDescription {
		t.Fatalf("unexpected skill tool: %+v", tool)
	}
	wantSchema := `{"$schema":"http://json-schema.org/draft-07/schema#","additionalProperties":false,"properties":{"name":{"type":"string"}},"required":["name"],"type":"object"}`
	encoded, err := json.Marshal(tool.Parameters, json.Deterministic(true))
	if err != nil || string(encoded) != wantSchema {
		t.Fatalf("skill schema = %s, error = %v", encoded, err)
	}

	session := &nativeSession{ctx: t.Context(), spec: Spec{Skills: packedSkillFixture, MaxSteps: 2}}
	known, err := session.Do(Command{Action: "tool", Name: "load_skill", Args: jsontext.Value(`{"name":"packed-layout"}`)})
	if err != nil || known.Error != "" || known.Text != `{"name":"packed-layout","instructions":"Use a 4px grid.\nKeep labels readable."}` {
		t.Fatalf("known skill: %+v, %v", known, err)
	}
	missing, err := session.Do(Command{Action: "tool", Name: "load_skill", Args: jsontext.Value(`{"name":"missing"}`)})
	if err != nil || missing.Error != "" || missing.Text != `{"error":"Unknown skill. Use a name from the available skills list."}` {
		t.Fatalf("missing skill: %+v, %v", missing, err)
	}
	invalid, err := session.Do(Command{Action: "tool", Name: "load_skill", Args: jsontext.Value(`{"name":"packed-layout","path":"/tmp/skill"}`)})
	if err != nil || invalid.Error != "Invalid arguments for this document tool." {
		t.Fatalf("invalid skill arguments: %+v, %v", invalid, err)
	}

	without := &nativeSession{ctx: t.Context(), spec: Spec{MaxSteps: 2}}
	unavailable, err := without.Do(Command{Action: "tool", Name: "load_skill", Args: jsontext.Value(`{"name":"packed-layout"}`)})
	if err != nil || unavailable.Error != "The document tool is unavailable." {
		t.Fatalf("skill exposed without configuration: %+v, %v", unavailable, err)
	}
}

func TestCanvasSkillInstructions(t *testing.T) {
	t.Parallel()
	const base = "Canvas instructions."
	if got := InstructionsWithSkills(base, nil); got != base {
		t.Fatalf("no-skill instructions changed: %q", got)
	}
	want := "Canvas instructions.\n\nAvailable skills (use load_skill):\npacked-layout: Pack content tightly"
	if got := InstructionsWithSkills(base, packedSkillFixture); got != want {
		t.Fatalf("skill instructions = %q, want %q", got, want)
	}
}

func TestCanvasSkillsAreBoundedBeforeOpeningBackend(t *testing.T) {
	t.Parallel()
	valid := packedSkillFixture[0]
	tests := []struct {
		name   string
		skills []Skill
	}{
		{name: "too many", skills: make([]Skill, maxSkills+1)},
		{name: "empty name", skills: []Skill{{Instructions: "instructions"}}},
		{name: "long name", skills: []Skill{{Name: strings.Repeat("n", maxSkillName+1), Instructions: "instructions"}}},
		{name: "long description", skills: []Skill{{Name: "name", Description: strings.Repeat("d", maxSkillDescription+1), Instructions: "instructions"}}},
		{name: "empty instructions", skills: []Skill{{Name: "name"}}},
		{name: "long instructions", skills: []Skill{{Name: "name", Instructions: strings.Repeat("i", maxSkillInstructions+1)}}},
		{name: "invalid UTF-8", skills: []Skill{{Name: "name", Instructions: "bad\xffinstructions"}}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if err := ValidateSkills(test.skills); !errors.Is(err, ErrProtocol) {
				t.Fatalf("ValidateSkills() = %v", err)
			}
			backend := Local{Executable: "/does/not/exist"}
			if _, _, err := backend.Open(t.Context(), Spec{OutputDir: t.TempDir(), Skills: test.skills}); !errors.Is(err, ErrProtocol) {
				t.Fatalf("Local.Open() = %v", err)
			}
		})
	}
	if err := ValidateSkills([]Skill{valid, {Name: strings.Repeat("题", 100), Description: strings.Repeat("😀", 512), Instructions: strings.Repeat("字", 31_999) + "\x00"}}); err != nil {
		t.Fatalf("valid skill rejected: %v", err)
	}
}
