package runtime

import (
	"context"
	"strings"

	"github.com/AraceaeDai/e-agent/go/extensions/skill"
	"github.com/AraceaeDai/e-agent/go/internal/prompt"
	"github.com/AraceaeDai/e-agent/go/sdk/event"
	"github.com/AraceaeDai/e-agent/go/sdk/model"
)

func (a *Agent) warn(text string) { a.emit(event.Event{Kind: event.Warning, Text: text}) }

func (a *Agent) buildPrompt(ctx context.Context) (model.Message, error) {
	if a.PromptBuilder != nil {
		msg, err := a.PromptBuilder(ctx, &a.Session)
		if err != nil {
			return model.Message{}, err
		}
		if msg.Role == "" {
			msg.Role = "system"
		}
		return msg, nil
	}
	if a.SystemPrompt != "" || (a.SkillProvider != nil && strings.TrimSpace(a.Root) == "") {
		s := a.SystemPrompt
		if a.SkillProvider != nil {
			if cat := skill.FormatCatalog(a.SkillProvider.ListSkills()); cat != "" {
				s += "\nAvailable skills:\n" + cat
			}
		}
		if a.Pending != nil {
			s += "\nSelected skill:\n" + a.Pending.Body
			a.Used = append(a.Used, *a.Pending)
			a.Pending = nil
		}
		return model.Message{Role: "system", Text: strings.TrimSpace(s)}, nil
	}
	msg := prompt.Build(&a.Session, a.Root, a.warn)
	if a.SkillProvider != nil {
		if cat := skill.FormatCatalog(a.SkillProvider.ListSkills()); cat != "" {
			msg.Text += "\n" + cat
		}
	}
	return msg, nil
}

func (a *Agent) prompt() model.Message {
	msg, _ := a.buildPrompt(context.Background())
	return msg
}

func (a *Agent) Skills() []skill.Skill {
	if a.SkillProvider != nil {
		return a.SkillProvider.ListSkills()
	}
	var all []skill.Skill
	skill.Catalog(a.Root, func(s skill.Skill) { all = append(all, s) }, a.warn)
	return all
}

func (a *Agent) SelectSkill(name string) bool {
	if a.SkillProvider != nil {
		if sk, ok := a.SkillProvider.LookupSkill(name); ok {
			a.Pending = &sk
			return true
		}
		return false
	}
	for _, s := range a.Skills() {
		if s.Name == name {
			a.Pending = &s
			return true
		}
	}
	return false
}
