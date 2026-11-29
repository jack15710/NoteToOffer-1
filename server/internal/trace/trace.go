// Package trace 数据动线（v3.5.2，移植主控 trace 模块适配 PivotPath）。
//
// 需求原话口径：数据链路检测与定位——写清楚数据调用在什么节点、什么函数、
// 哪一行进行传输和调用大模型。owner 原话（主控）："素材进去以后每个处理点怎么处理的、
// 代码在哪行，要让我看到这个数据动线，我直接去找代码"。
//
// 设计（与主控同源）：
//   - 每个业务动作（深挖/面试评估/出题/成长重验/行业日更/admin 试发）一条动线 Trace；
//   - 每个处理点 Step：id/title/note/code_ref（runtime.Caller 自动捕获 file:line，
//     代码挪行号自动跟）/fn/input/output 摘要/decision/dur_ms/meta/children 步骤树；
//   - ctx 携带 *Rec 贯穿多跳：llm.Manager 在 completeJSON 入口 Ensure——ctx 无 Rec
//     但带 Biz 归因时自动开账（业务代码零改动全覆盖）；completeVia 经 ctx 取到
//     llm_call 的 Span，每次 HTTP attempt 挂为其子步骤（"哪一行发起传输"= http.code_ref）；
//   - 落盘 data/traces/{id}.json（原子写），保留最近 Keep 条（默认 200）；
//   - 摘要封顶（400 rune）——动线看链路不看全文，全文在 llm_logs。
//
// 使用（llm 层自动模式，业务无感）：
//
//      rec, ctx := store.Ensure(ctx, biz.Type, accountID, biz.ID) // 有则续，无则开
//      sp := rec.Begin("assemble", "槽位装配")                     // code_ref 自动=调用点 file:line
//      sp.Meta("prefix_hash", h).Out("前缀 3 段/尾部 2 段").End()
//      rec.Finish(true, "")
package trace

import (
        "context"
        "crypto/rand"
        "encoding/hex"
        "encoding/json"
        "fmt"
        "os"
        "path/filepath"
        "runtime"
        "sort"
        "strings"
        "sync"
        "time"
)

/* ---------- 结构 ---------- */

// Step 处理点（数据动线的节点；CodeRef 是定位锚点）
type Step struct {
        ID       string            `json:"id"`
        Title    string            `json:"title"`
        Note     string            `json:"note,omitempty"`
        CodeRef  string            `json:"code_ref"` // runtime.Caller 捕获 file:line（自动跟代码挪行）
        Fn       string            `json:"fn,omitempty"`
        Input    string            `json:"input,omitempty"` // 摘要（封顶）
        Output   string            `json:"output,omitempty"`
        Decision string            `json:"decision,omitempty"` // 闸门/路由等判定结果
        Error    string            `json:"error,omitempty"`    // 本步骤错误（动线级错误另有 Trace.ErrorMsg）
        DurMs    int64             `json:"dur_ms"`
        Meta     map[string]string `json:"meta,omitempty"`
        Children []Step            `json:"children,omitempty"`

        started time.Time
}

// Trace 一条完整数据动线
type Trace struct {
        ID        string `json:"id"`
        Kind      string `json:"kind"` // deepdig | interview | growth | industry | admin
        Account   string `json:"account"`
        BizID     string `json:"biz_id"`
        CreatedAt string `json:"created_at"`
        TotalMs   int64  `json:"total_ms"`
        Steps     []Step `json:"steps"`
        OK        bool   `json:"ok"`
        ErrorMsg  string `json:"error,omitempty"`
}

// Rec 可变动线记录器（ctx 携带；锁内维护步骤树，支持嵌套子步骤）
type Rec struct {
        ID        string
        Kind      string
        Account   string
        BizID     string
        CreatedAt time.Time

        mu       sync.Mutex
        steps    []Step
        errMsg   string
        finished bool

        store *Store
}

// Span 进行中的步骤（End 收口挂树；Child 挂子步骤）
type Span struct {
        rec    *Rec
        s      *Step
        parent *Span
        kids   []Step
}

type ctxKeyRec struct{}
type ctxKeySpan struct{}

/* ---------- 开账 / 取账 ---------- */

// WithRec 把 Rec 挂进 ctx（业务入口主动开账用；llm 层自动模式不必调）
func WithRec(ctx context.Context, r *Rec) context.Context {
        return context.WithValue(ctx, ctxKeyRec{}, r)
}

// RecFrom 取 Rec（无则 nil）
func RecFrom(ctx context.Context) *Rec {
        if ctx == nil {
                return nil
        }
        if r, ok := ctx.Value(ctxKeyRec{}).(*Rec); ok {
                return r
        }
        return nil
}

// NewRec 直接构造（不挂 ctx；配合 WithRec 用）
func NewRec(kind, account, bizID string) *Rec {
        return &Rec{ID: NewID(), Kind: kind, Account: account, BizID: bizID, CreatedAt: time.Now().UTC()}
}

// Ensure ctx 有 Rec 则续用（多跳同动线）；无则按 (kind, account, bizID) 开新账并挂回 ctx。
// llm.Manager.completeJSON 入口调用——业务代码零改动即全链路覆盖。
func (st *Store) Ensure(ctx context.Context, kind, account, bizID string) (*Rec, context.Context) {
        if r := RecFrom(ctx); r != nil {
                return r, ctx
        }
        r := NewRec(kind, account, bizID)
        r.store = st
        return r, WithRec(ctx, r)
}

// NewID trc + 12 hex + nano 尾（与主控 flow.NewID 同款风格）
func NewID() string {
        b := make([]byte, 6)
        _, _ = rand.Read(b)
        return fmt.Sprintf("trc%s%05d", hex.EncodeToString(b), time.Now().UnixNano()%100000)
}

/* ---------- 步骤 ---------- */

// Begin 开一个顶层步骤（code_ref/fn 自动捕获调用点——代码挪行自动跟）
func (r *Rec) Begin(id, title string) *Span {
        if r == nil {
                return nil // 无动线时静默 no-op（trace 未接线/非业务调用）
        }
        return &Span{rec: r, s: captureStep(id, title)}
}

// Child 在本步骤下开子步骤（如 llm_call 下的每次 http attempt）
func (sp *Span) Child(id, title string) *Span {
        if sp == nil {
                return nil
        }
        return &Span{rec: sp.rec, s: captureStep(id, title), parent: sp}
}

// WithSpan 把进行中的 Span 挂 ctx（completeJSON → completeVia 传递 llm_call 步骤用）
func WithSpan(ctx context.Context, sp *Span) context.Context {
        return context.WithValue(ctx, ctxKeySpan{}, sp)
}

// SpanFrom 取进行中的 Span（无则 nil）
func SpanFrom(ctx context.Context) *Span {
        if ctx == nil {
                return nil
        }
        if sp, ok := ctx.Value(ctxKeySpan{}).(*Span); ok {
                return sp
        }
        return nil
}

// captureStep 捕获调用方位置（Begin/Child 的调用点）
func captureStep(id, title string) *Step {
        pc, file, line, _ := runtime.Caller(2) // 0=captureStep 1=Begin/Child 2=调用方
        fn := ""
        if f := runtime.FuncForPC(pc); f != nil {
                fn = shortFn(f.Name())
        }
        return &Step{ID: id, Title: title, CodeRef: fmt.Sprintf("%s:%d", shortPath(file), line), Fn: fn, started: time.Now()}
}

func (sp *Span) Note(s string) *Span   { if sp != nil { sp.s.Note = clip(s) }; return sp }
func (sp *Span) In(s string) *Span     { if sp != nil { sp.s.Input = clip(s) }; return sp }
func (sp *Span) Out(s string) *Span    { if sp != nil { sp.s.Output = clip(s) }; return sp }
func (sp *Span) Decide(s string) *Span { if sp != nil { sp.s.Decision = clip(s) }; return sp }

// Fail2 本步骤记错误（链路级错误另有 Rec.Fail / Finish）
func (sp *Span) Fail2(errMsg string) *Span {
        if sp != nil {
                sp.s.Error = clip(errMsg)
        }
        return sp
}
func (sp *Span) Meta(k, v string) *Span {
        if sp != nil {
                if sp.s.Meta == nil {
                        sp.s.Meta = map[string]string{}
                }
                sp.s.Meta[k] = clip(v)
        }
        return sp
}

// End 计时收口并挂树：子步骤挂父 kids；顶层步骤进动线 Steps
func (sp *Span) End() {
        if sp == nil {
                return
        }
        sp.s.DurMs = time.Since(sp.s.started).Milliseconds()
        if sp.parent != nil {
                p := sp.parent
                p.rec.mu.Lock()
                p.kids = append(p.kids, *sp.s)
                p.rec.mu.Unlock()
                return
        }
        sp.rec.mu.Lock()
        sp.s.Children = sp.kids
        sp.rec.steps = append(sp.rec.steps, *sp.s)
        sp.rec.mu.Unlock()
}

/* ---------- 收账 ---------- */

// Fail 记错误信息（不收口；收口走 Finish）
func (r *Rec) Fail(errMsg string) {
        if r == nil {
                return
        }
        r.mu.Lock()
        r.errMsg = clip(errMsg)
        r.mu.Unlock()
}

// Finish 动线收口：原子落盘 data/traces/{id}.json（OK = 显式 ok 且无 Fail 记录）
func (r *Rec) Finish(ok bool, errMsg string) {
        if r == nil || r.finished {
                return
        }
        r.finished = true
        if errMsg != "" {
                r.mu.Lock()
                r.errMsg = clip(errMsg)
                r.mu.Unlock()
        }
        if r.store == nil {
                return
        }
        r.mu.Lock()
        tr := Trace{
                ID: r.ID, Kind: r.Kind, Account: r.Account, BizID: r.BizID,
                CreatedAt: r.CreatedAt.Format(time.RFC3339),
                TotalMs:   time.Since(r.CreatedAt).Milliseconds(),
                Steps:     r.steps, OK: ok && r.errMsg == "", ErrorMsg: r.errMsg,
        }
        r.mu.Unlock()
        r.store.Save(tr)
}

/* ---------- 存储（按 id 文件，原子写，滚动保留） ---------- */

// Store 动线存储（data/traces；nil-safe 一切方法）
type Store struct {
        Dir  string
        Keep int // 保留条数（默认 200）

        mu sync.Mutex
}

// NewStore 构造（dir 空=不落盘，仅内存）
func NewStore(dir string) *Store {
        if dir == "" {
                return &Store{}
        }
        return &Store{Dir: filepath.Join(dir, "traces"), Keep: 200}
}

func (st *Store) keep() int {
        if st == nil || st.Keep <= 0 {
                return 200
        }
        return st.Keep
}

// Save 原子写单条 + 滚动裁剪（失败静默——动线是可观测性，不阻塞业务）
func (st *Store) Save(tr Trace) {
        if st == nil || st.Dir == "" {
                return
        }
        st.mu.Lock()
        defer st.mu.Unlock()
        _ = os.MkdirAll(st.Dir, 0o755)
        b, err := json.MarshalIndent(tr, "", "  ")
        if err != nil {
                return
        }
        tmp := filepath.Join(st.Dir, tr.ID+".tmp")
        if err := os.WriteFile(tmp, b, 0o644); err != nil {
                return
        }
        if err := os.Rename(tmp, filepath.Join(st.Dir, tr.ID+".json")); err != nil {
                return
        }
        st.pruneLocked()
}

func (st *Store) pruneLocked() {
        entries, err := os.ReadDir(st.Dir)
        if err != nil || len(entries) <= st.keep() {
                return
        }
        names := make([]string, 0, len(entries))
        for _, e := range entries {
                if strings.HasSuffix(e.Name(), ".json") {
                        names = append(names, e.Name())
                }
        }
        sort.Strings(names) // id 含时间成分，字典序≈时间序
        for _, n := range names[:len(names)-st.keep()] {
                _ = os.Remove(filepath.Join(st.Dir, n))
        }
}

// List 最近动线（新的在前）
func (st *Store) List(limit int) []Trace {
        if st == nil || st.Dir == "" {
                return nil
        }
        if limit <= 0 || limit > 500 {
                limit = 50
        }
        entries, err := os.ReadDir(st.Dir)
        if err != nil {
                return nil
        }
        names := make([]string, 0, len(entries))
        for _, e := range entries {
                if strings.HasSuffix(e.Name(), ".json") {
                        names = append(names, e.Name())
                }
        }
        sort.Sort(sort.Reverse(sort.StringSlice(names)))
        out := []Trace{}
        for _, n := range names {
                if len(out) >= limit {
                        break
                }
                b, err := os.ReadFile(filepath.Join(st.Dir, n))
                if err != nil {
                        continue
                }
                var tr Trace
                if json.Unmarshal(b, &tr) == nil {
                        out = append(out, tr)
                }
        }
        return out
}

// Get 单条动线详情
func (st *Store) Get(id string) (*Trace, bool) {
        if st == nil || st.Dir == "" || id == "" || len(id) > 64 || strings.ContainsAny(id, "/\\.") {
                return nil, false
        }
        b, err := os.ReadFile(filepath.Join(st.Dir, id+".json"))
        if err != nil {
                return nil, false
        }
        var tr Trace
        if err := json.Unmarshal(b, &tr); err != nil {
                return nil, false
        }
        return &tr, true
}

/* ---------- 工具 ---------- */

func clip(s string) string {
        const max = 400 // rune 封顶：动线看链路不看全文（全文在 llm_logs）
        if len([]rune(s)) <= max {
                return s
        }
        r := []rune(s)
        return string(r[:max]) + fmt.Sprintf("…(截断，共 %d rune)", len(r))
}

func shortPath(p string) string {
        // 项目内路径收敛为 internal/... 相对形态（跨机可比）
        if i := strings.Index(p, "internal/"); i > 0 {
                return p[i:]
        }
        return p
}

func shortFn(full string) string {
        if i := strings.LastIndex(full, "/"); i >= 0 {
                return full[i+1:]
        }
        return full
}
