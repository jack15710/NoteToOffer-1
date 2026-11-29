// Package roundtable 圆桌评审域（v4.0）：S30 结构化意见生成、直播调度器（director）、
// 会议纪要组装与可见性裁剪（entitlement 在响应组装层强制——「free 层不下发」A6 模式）。
//
// 设计纪律（开发文档 §5）：
//   - 一次生成、两个渲染上下文：直播层与纪要层消费同一份 roundtable_opinions，
//     直播事件按 director 时间轴回放（所见即所存：reveal 事件内容与 opinion 逐字一致）；
//   - 内容真实、节奏导演：director 只编排释放节奏，绝不编造内容；
//   - 付费裁剪全部发生在响应组装层（DB 存权威全量，free 响应剔除 paid 全文——§10.4 断言）；
//   - 计分零 LLM：维度展示分 = dim_raw + B_dim·n/(n+m) 纯函数（§5.6.1，单调不减）。
package roundtable

import "fmt"

/* ---------- 角色体系（§3.1 产品文案全集，逐字锁定） ---------- */

const (
        RoleAIScreen          = "ai_screen"
        RoleHR                = "hr"
        RoleJuniorInterviewer = "junior_interviewer"
        RoleHiringManager     = "hiring_manager"
        RoleExecutive         = "executive"
)

// RoleOrder 流水线序（全局锁定：首页空桌座位序、直播点亮序、纪要页座位条序、意见标签色环）
var RoleOrder = []string{RoleAIScreen, RoleHR, RoleJuniorInterviewer, RoleHiringManager, RoleExecutive}

// RoleTitle 头衔（UI 座位铭牌 / 角色卡 / stage label 同源）
var RoleTitle = map[string]string{
        RoleAIScreen:          "AI 初筛 · 关键词扫描",
        RoleHR:                "HR 经理 · 8 年科技行业招聘",
        RoleJuniorInterviewer: "初级面试官 · 技术面",
        RoleHiringManager:     "用人经理 · 业务负责人",
        RoleExecutive:         "高层 · 拍板人",
}

// RoleShort 短头衔（座位 chip / 组头）
var RoleShort = map[string]string{
        RoleAIScreen:          "AI 初筛",
        RoleHR:                "HR 经理",
        RoleJuniorInterviewer: "初级面试官",
        RoleHiringManager:     "用人经理",
        RoleExecutive:         "高层",
}

// RoleManifesto 人设宣言（§3.1 逐字）
var RoleManifesto = map[string]string{
        RoleAIScreen:          "招聘系统怎么读你的简历，我就先怎么读一遍。",
        RoleHR:                "我每天看 200 份简历，平均每份 38 秒。",
        RoleJuniorInterviewer: "简历上每一行，我都可能追问 10 分钟。",
        RoleHiringManager:     "我要在 6 个月内看到你出活。",
        RoleExecutive:         "我最后只看一件事：这个人三年后值不值得。",
}

// RolePhilosophy 评分哲学（§3.1 逐字）
var RolePhilosophy = map[string]string{
        RoleAIScreen:          "机器不看潜力，只看命中。",
        RoleHR:                "内容再好，读不下去就是减分。",
        RoleJuniorInterviewer: "写不出来的深度，等于没有。",
        RoleHiringManager:     "我招的是能解决问题的人，不是技能清单。",
        RoleExecutive:         "单点强不稀奇，结构稳才长久。",
}

// RoleSample 样例评审（角色卡内展示用，§3.1 逐字）
var RoleSample = map[string]string{
        RoleAIScreen:          "目标方向核心词命中 17/24——剩下 7 个里，有 3 个你其实做过但没写出来。",
        RoleHR:                "这段经历写了 3 行，但没有一个数字。",
        RoleJuniorInterviewer: "你说『负责性能优化』——从多少优化到多少？用了多长时间？",
        RoleHiringManager:     "你最近这段项目经历，跳出了几个我要追问的点。",
        RoleExecutive:         "五位的数据我都看完了。结论，马上说。",
}

// RoleProp 视觉道具（§3.1：靠道具与构图说话，禁止脸谱 casting）
var RoleProp = map[string]string{
        RoleAIScreen:          "扫描仪",
        RoleHR:                "工牌",
        RoleJuniorInterviewer: "终端屏",
        RoleHiringManager:     "白板",
        RoleExecutive:         "落地窗",
}

// RoleColorToken 色板令牌（Theme.swift 同源键名；客户端按此渲染色环）
var RoleColorToken = map[string]string{
        RoleAIScreen:          "blue",
        RoleHR:                "yellow",
        RoleJuniorInterviewer: "green",
        RoleHiringManager:     "accent",
        RoleExecutive:         "violet",
}

// FreeRoles 免费角色（ai_screen / hr）——可见性规则的商业红线（§5.3）
var FreeRoles = map[string]bool{RoleAIScreen: true, RoleHR: true}

// IsPaidRole 付费角色（junior_interviewer / hiring_manager / executive）
func IsPaidRole(role string) bool { return !FreeRoles[role] }

// RoleDimensions 认领矩阵（§3.3；意见 dimension 硬校验）
var RoleDimensions = map[string][]string{
        RoleAIScreen:          {"D1"},
        RoleHR:                {"D2", "D3"},
        RoleJuniorInterviewer: {"D4", "D5", "D6"},
        RoleHiringManager:     {"D4", "D6", "D7", "D8"},
        RoleExecutive:         {"D1", "D2", "D3", "D4", "D5", "D6", "D7", "D8"},
}

// DimensionName 八维名称（§3.2 逐字）
var DimensionName = map[string]string{
        "D1": "关键词与术语",
        "D2": "格式与表达",
        "D3": "岗位匹配度",
        "D4": "成就量化",
        "D5": "专业深度",
        "D6": "细节可信度",
        "D7": "成长轨迹",
        "D8": "业务价值",
}

// DimensionOrder 雷达轴序（顶点正上顺时针 D1→D8）
var DimensionOrder = []string{"D1", "D2", "D3", "D4", "D5", "D6", "D7", "D8"}

// FreeDimension 免费维度（D1-D3 = AI + HR 认领的卫生层）
func FreeDimension(dim string) bool { return dim == "D1" || dim == "D2" || dim == "D3" }

// RoleClaimDimension 认领矩阵硬校验：dim ∈ 该角色认领集
func RoleClaimDimension(role, dim string) bool {
        for _, d := range RoleDimensions[role] {
                if d == dim {
                        return true
                }
        }
        return false
}

// RoleIntroCards 五角色档案卡（§3.1 五要素逐字——role-intro 端点下发，便于热更）
func RoleIntroCards() []map[string]any {
        cards := make([]map[string]any, 0, len(RoleOrder))
        for _, role := range RoleOrder {
                cards = append(cards, map[string]any{
                        "role":            role,
                        "title":           RoleTitle[role],
                        "short":           RoleShort[role],
                        "manifesto":       RoleManifesto[role],
                        "dimensions":      RoleDimensions[role],
                        "dimension_names": dimensionNames(RoleDimensions[role]),
                        "philosophy":      RolePhilosophy[role],
                        "sample":          RoleSample[role],
                        "prop":            RoleProp[role],
                        "color":           RoleColorToken[role],
                        "free":            FreeRoles[role],
                        "disclosure":      "按真实招聘流程建模的 AI 评审角色",
                })
        }
        return cards
}

func dimensionNames(dims []string) []string {
        out := make([]string, 0, len(dims))
        for _, d := range dims {
                out = append(out, DimensionName[d])
        }
        return out
}

/* ---------- 结构化意见（§5.1：一次生成，两个渲染上下文） ---------- */

// 意见交互五 status（§5.6.3 定案）
const (
        StatusPending    = "pending"
        StatusAccepted   = "accepted"   // 模板直落或填槽提交（disadvantage w=2；advantage w=0）
        StatusEdited     = "edited"    // 改写模板结构落地（w=1）
        StatusRejected   = "rejected"  // 说不通（reason 必填，w=0）
        StatusDeferred   = "deferred"  // 素材待补（计处理率，w=0）
        StatusConverted  = "converted" // 优势转劣势（reason 必填，w=0）
)

// 交互记账权重（服务端组装层赋值，不进请求体——§5.1 注）
const (
        WeightAdopt = 2 // 模板直落 / 填槽提交
        WeightEdit  = 1 // 改写模板结构落地
        WeightZero  = 0 // 拒绝 / 待补 / 转换 / 优势确认
)

// Template 改进模板（通用写法 + 填空位，不替用户编造）
type Template struct {
        Pattern       string   `json:"pattern"`
        SlotsHint     []string `json:"slots_hint"`
        ExampleFilled string   `json:"example_filled"`
}

// Opinion 圆桌意见（服务端存储与纪要渲染的完整形态；§5.1 十一键 + 交互列）
type Opinion struct {
        ID            string    `json:"id"`
        Seq           int       `json:"seq"` // 角色内编排序（与 StreamEvent.seq 全场事件序同名不同义）
        Role          string    `json:"role"`
        Type          string    `json:"type"` // advantage | disadvantage
        Dimension     string    `json:"dimension"`
        Content       string    `json:"content"`
        EvidenceQuote string    `json:"evidence_quote"`
        ResumeLineRef string    `json:"resume_line_ref"`
        IndustryBand  string    `json:"industry_band"`
        Impact        string    `json:"impact"` // high | mid | low（锐度自标，直播筛选用）
        Template      *Template `json:"template,omitempty"`
        Weight        int       `json:"weight"` // 服务端赋值（交互后 sticky max，见 store.go）
        Status        string    `json:"status"`
        EditedText    string    `json:"edited_text,omitempty"`
        Reason        string    `json:"reason,omitempty"`
        ProcessedAt   string    `json:"processed_at,omitempty"`
        RevealedPersist bool    `json:"revealed_persist"` // v4.2 F4：任意 pro 窗口内 reveal 过即置位，落库不回退（grandfather）
}

// StreamEvent 直播事件（director 产出，客户端消费；§5.1）
type StreamEvent struct {
        Seq             int    `json:"seq"` // 全场单调递增
        TMs             int    `json:"t_ms"` // 相对开播毫秒数（director 时钟）
        Kind            string `json:"kind"` // reveal | truncated | count | seat | verdict
        Role            string `json:"role,omitempty"`
        OpinionID       string `json:"opinion_id,omitempty"`
        Content         string `json:"content,omitempty"` // truncated 时为截断文本（§5.3 规则）
        Dimension       string `json:"dimension,omitempty"`
        Impact          string `json:"impact,omitempty"`
        State           string `json:"state,omitempty"`            // seat 事件：empty|seated|speaking|verdict_done
        DimensionScores any    `json:"dimension_scores,omitempty"` // seat 事件 pro 层「已表态」徽章数据（free 层剔除，§5.4）
        Headline        string `json:"headline,omitempty"`         // verdict
        Closing         string `json:"closing_statement,omitempty"` // verdict
}

// 事件 kind 枚举
const (
        EventReveal    = "reveal"
        EventTruncated = "truncated"
        EventCount     = "count"
        EventSeat      = "seat"
        EventVerdict   = "verdict"
)

// 座位状态值域（§5.4 锁定：empty | seated | speaking | verdict_done）
const (
        SeatEmpty       = "empty"
        SeatSeated      = "seated"
        SeatSpeaking    = "speaking"
        SeatVerdictDone = "verdict_done"
)

/* ---------- S30 输出（§5.2 输出 Schema） ---------- */

// RoleReview 单角色评审产物
type RoleReview struct {
        DimensionScores map[string]float64 `json:"dimension_scores"`
        Opinions        []Opinion          `json:"opinions"`
        Closing         string             `json:"closing_statement,omitempty"` // executive only
}

// IndustryBand 行业大致得分带（四档语义 + 区间）
type IndustryBand struct {
        Band  string    `json:"band"`  // 顶尖|上游|中位|偏下
        Range []float64 `json:"range"` // [58, 67]
}

// S30Output 一次圆桌评审的完整产物
type S30Output struct {
        RoleReviews   map[string]*RoleReview   `json:"role_reviews"`
        IndustryBands map[string]*IndustryBand `json:"industry_bands"`
        Headline      string                  `json:"headline"`
}

// ValidBands 合法档位
var ValidBands = map[string]bool{"顶尖": true, "上游": true, "中位": true, "偏下": true}

// ValidImpact 合法锐度
var ValidImpact = map[string]bool{"high": true, "mid": true, "low": true}

// ValidOpinionType 合法意见类型
var ValidOpinionType = map[string]bool{"advantage": true, "disadvantage": true}

/* ---------- S31 / S32（润色与方向重评） ---------- */

// S31Output 润色产物
type S31Output struct {
        Polished []PolishedSection `json:"polished"`
}

// PolishedSection 单段润色 diff
type PolishedSection struct {
        SectionID     string        `json:"section_id"`
        PolishedText  string        `json:"polished_text"`
        Changes       []PolishChange `json:"changes"`
}

// PolishChange 单处改动
type PolishChange struct {
        Type   string `json:"type"` // merge | verb | format | dedup
        Before string `json:"before"`
        After  string `json:"after"`
        Reason string `json:"reason"` // ≤20 字
}

// S32Output 方向重评产物
type S32Output struct {
        DirectionWeights map[string]float64    `json:"direction_weights"`
        WeightRationale  string                `json:"weight_rationale"`
        DimensionScores  map[string]float64    `json:"dimension_scores"`
        IndustryBands    map[string]*IndustryBand `json:"industry_bands"`
        DeltaOpinions    []DeltaOpinion        `json:"delta_opinions"`
        TopFocus         []string              `json:"top_focus"`
}

// DeltaOpinion 与主评审有差异的意见（opinion 同构 + relation/vs_main）
type DeltaOpinion struct {
        Opinion
        Relation string `json:"relation"` // reversed | new | stronger | weaker
        VsMain   string `json:"vs_main"`
}

func rtErr(code, msg string) error { return fmt.Errorf("roundtable %s: %s", code, msg) }
