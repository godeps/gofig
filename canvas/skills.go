package canvas

import (
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

const (
	maxSkills             = 16
	maxSkillName          = 100
	maxSkillDescription   = 1024
	maxSkillInstructions  = 32_000
	loadSkillDescription  = "Load the complete instructions of a skill supplied for this design task."
	unknownSkill          = "Unknown skill. Use a name from the available skills list."
	availableSkillsHeader = "Available skills (use load_skill):"
)

// ValidateSkills 按发布版 TS 的 UTF-16 长度上限校验会话技能。
func ValidateSkills(skills []Skill) error {
	if len(skills) > maxSkills {
		return ErrProtocol
	}
	for _, skill := range skills {
		if !validSkillText(skill.Name, 1, maxSkillName) ||
			!validSkillText(skill.Description, 0, maxSkillDescription) ||
			!validSkillText(skill.Instructions, 1, maxSkillInstructions) {
			return ErrProtocol
		}
	}
	return nil
}

func validSkillText(value string, minimum, maximum int) bool {
	if !utf8.ValidString(value) {
		return false
	}
	units := 0
	for _, r := range value {
		units += utf16.RuneLen(r)
		if units > maximum {
			return false
		}
	}
	return units >= minimum
}

// InstructionsWithSkills 追加与发布版 TS 调度器相同的技能发现段落。
func InstructionsWithSkills(base string, skills []Skill) string {
	if len(skills) == 0 {
		return base
	}
	var prompt strings.Builder
	prompt.Grow(len(base) + len(availableSkillsHeader) + 2)
	prompt.WriteString(base)
	prompt.WriteString("\n\n")
	prompt.WriteString(availableSkillsHeader)
	for _, skill := range skills {
		prompt.WriteByte('\n')
		prompt.WriteString(skill.Name)
		prompt.WriteString(": ")
		prompt.WriteString(skill.Description)
	}
	return prompt.String()
}
