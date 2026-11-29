// language_r72.go — 题目语言判断与 S14 槽位选择。
package interview

import (
	"strings"

	"pivotpath/server/internal/resume"
)

const questionCJKThreshold = 0.30

func questionLanguageOfText(text string) string {
	if resume.CJKRatio(text) >= questionCJKThreshold {
		return "zh"
	}
	return "en"
}

// questionLanguageForCreate：完整/有简历按简历正文；快面无简历按岗位+公司。
func questionLanguageForCreate(req CreateRequest, resumeText string) string {
	if strings.TrimSpace(resumeText) != "" {
		return questionLanguageOfText(resumeText)
	}
	return questionLanguageOfText(strings.TrimSpace(req.Position + " " + req.Company))
}

func (s *Service) s14Slot(lang string) string {
	if lang == "zh" {
		if s != nil && s.Cfg != nil && s.Cfg.Slot("S14_ZH") != nil {
			return "S14_ZH"
		}
	} else if s != nil && s.Cfg != nil && s.Cfg.Slot("S14_EN") != nil {
		return "S14_EN"
	}
	return "S14" // 旧/未拆分部署的兼容别名
}

func (s *Service) sessionQuestionLanguage(sid string) string {
	var lang string
	_ = s.DB.QueryRow(`SELECT COALESCE(question_language,'') FROM interview_sessions WHERE id=?`, sid).Scan(&lang)
	return lang
}

// voiceForLanguage 服务端 TTS 音色：zh→tongtong（voice）；en→voice_en。
func (s *Service) voiceForLanguage(lang, interviewerVoice string) string {
	cfg := s.Cfg.Server().Interview.TTS
	switch lang {
	case "en":
		if strings.TrimSpace(cfg.VoiceEN) != "" {
			return cfg.VoiceEN
		}
	case "zh":
		if strings.TrimSpace(cfg.Voice) != "" {
			return cfg.Voice
		}
	}
	if strings.TrimSpace(interviewerVoice) != "" {
		return interviewerVoice
	}
	return cfg.Voice
}
