package jobs

import _ "embed"

// SourceDiscoverySlot 岗位源自动推荐的 LLM 槽位（r21）。
// 默认正文随二进制 go:embed；启动时由 resume.EnsureRuntimePromptSlots 注册为 prompt_versions v1 active，
// 后台 /admin/platform/prompts 可改正文/发布；运行时优先读 DB active body，缺失时回退 embed。
const SourceDiscoverySlot = "JOB_SOURCE_DISCOVERY_EN"

//go:embed prompts/job_source_discovery_en.txt
var sourceDiscoveryTemplate string

// SourceDiscoveryPrompt 返回 go:embed 默认正文（注册/兜底用）。
func SourceDiscoveryPrompt() string { return sourceDiscoveryTemplate }
