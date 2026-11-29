// Package version 版本指纹（构建时 -ldflags 注入；缺省为开发态）
package version

var (
	Version = "v7.1.0" // v7.1：快照/PT 4.3/P2 1.0/评审意见/付费墙 + 后端核心闭环。
	Commit  = "dev"
)
