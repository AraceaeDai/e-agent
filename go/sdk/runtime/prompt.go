package runtime

import (
	"eagent/extensions/skill"
	"eagent/internal/prompt"
	"eagent/sdk/event"
	"eagent/sdk/model"
)

func (a *Agent) warn(text string) { a.emit(event.Event{Kind: event.Warning, Text: text}) }

func (a *Agent) prompt() model.Message { return prompt.Build(&a.Session, a.Root, a.warn) }

func (a *Agent) Skills() []skill.Skill {
	var all []skill.Skill
	skill.Catalog(a.Root, func(s skill.Skill) { all = append(all, s) }, a.warn)
	return all
}

func (a *Agent) SelectSkill(name string) bool {
	for _, s := range a.Skills() {
		if s.Name == name {
			a.Pending = &s
			return true
		}
	}
	return false
}
