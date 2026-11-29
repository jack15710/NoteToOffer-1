// Package httpapi 总路由与中间件。
// 路由纪律：全部挂在 /api/ 前缀下；业务错误走信封；静态资源/后续 admin 页单独挂载。
package httpapi

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"pivotpath/server/internal/account"
	"pivotpath/server/internal/admin2"
	"pivotpath/server/internal/analytics"
	"pivotpath/server/internal/applepay"
	"pivotpath/server/internal/asr"
	"pivotpath/server/internal/bragcoach"
	"pivotpath/server/internal/campaign"
	"pivotpath/server/internal/cfgver"
	"pivotpath/server/internal/commerce"
	"pivotpath/server/internal/config"
	"pivotpath/server/internal/contentintel"
	"pivotpath/server/internal/deepdig"
	"pivotpath/server/internal/directions"
	"pivotpath/server/internal/entitlements"
	"pivotpath/server/internal/growth"
	"pivotpath/server/internal/growthos"
	"pivotpath/server/internal/industry"
	"pivotpath/server/internal/interview"
	"pivotpath/server/internal/invite"
	"pivotpath/server/internal/jobs"
	"pivotpath/server/internal/ledger"
	"pivotpath/server/internal/llm"
	"pivotpath/server/internal/notify"
	"pivotpath/server/internal/ops"
	"pivotpath/server/internal/opsplan"
	"pivotpath/server/internal/payment"
	"pivotpath/server/internal/qbank"
	"pivotpath/server/internal/resume"
	"pivotpath/server/internal/roundtable"
	"pivotpath/server/internal/runtimecfg"
	"pivotpath/server/internal/school"
	"pivotpath/server/internal/secretbox"
	"pivotpath/server/internal/store"
	"pivotpath/server/internal/student"
	"pivotpath/server/internal/studentresume"
	"pivotpath/server/internal/trace"
	"pivotpath/server/internal/tts"
	"pivotpath/server/internal/version"
	"pivotpath/server/internal/writeback"
)

// Server 聚合全部依赖（随里程碑增长）
type Server struct {
	Cfg           *config.Manager
	Store         *store.Store
	Accounts      *account.Service
	Commerce      *commerce.Service
	Dig           *deepdig.Service
	Growth        *growth.Service
	IV            *interview.Service
	Bank          *qbank.Service
	Campaign      *campaign.Service
	Industry      *industry.Service        // v3.5：行业动态库
	Ops           *ops.Service             // v3.5：运营分析
	CfgVer        *cfgver.Service          // v3.5.1：配置版本中心（快照/一键启用/每场成本核算）
	TTSSvc        *tts.Service             // v3.5：云 TTS 网关
	ASRSvc        *asr.Service             // v3.5：云 ASR 网关
	Traces        *trace.Store             // v3.5.2：数据动线存储（链路检测与定位）
	LLM           *llm.Manager             // v3.9.6：资产工坊直接调槽位（业务域之外的首个 httpapi 直调点）
	Roundtable    *roundtable.Service      // v4.0：圆桌评审域（直播/纪要/润色/方向/埋点）
	Writeback     *writeback.Service       // v4.5：回写管线（captures 整理入队/消费）
	Directions    *directions.Service      // v4.5：方向实体（新建/聚合/生成流）
	Admin2        *admin2.Service          // v6.0：Admin Console 2.0（配置中心/AB/LLM 路由/指标字典）
	GrowthOS      *growthos.Service        // v6.0：Growth OS（CRM/内容/排期/人工待办/收件箱/归因）
	Payment       *payment.Service         // v6.2：支付层（订单/优惠券/退款/锁价/webhook）
	Apple         *applepay.Service        // v6.4：Apple 内购（StoreKit 2 JWS 验签 + 通知 V2）
	CIE           *contentintel.Service    // v8.0：内容情报引擎
	OSPlan        *opsplan.Service         // v9.2：运营计划编排
	Student       *student.Service         // v6.0：学生版域（Sprint 0 + W1 M0）
	School        *school.Service          // v6.0：学校 Console Lite 域（租户隔离）
	Resume        *resume.Service          // v7.1：快照/评审/重写（B1–B8）
	StudentResume *studentresume.Service   // r37：学生评审/重写独立服务（不共享普通 P1/P2）
	BragCoach     *bragcoach.Service       // r45a：随手记「问教练」v2（thread/versions，旧 /api/coach/* 兼容）
	BragDigest    *bragcoach.DigestService // r54：Brag 批量 digest（30 条一次 LLM）
	Entitlements  *entitlements.Service    // r11：唯一配额/层级入口（所有 handler 共用；不各自写 cap）
	Invite        *invite.Service          // r17：邀请制灰度邀请码（生成/兑换/撤销）
	Ledger        *ledger.Service          // r10：brag 账本（episodes / weekly digests / growth actions）
	Jobs          *jobs.Service            // r21：岗位发现（公开 ATS）+ USCIS H-1B 公开历史
	AdminToken    string
	CfgDir        string
	DataDir       string // r99：数据目录（读 data/llm_logs 留证）
	// AuthMailer 注册/绑定验证码邮件通道（nil=未配置，写日志由 account 层负责）。
	AuthMailer func(to, subject, body string) error
	mux        *http.ServeMux
	reqID      atomic.Int64
}

// New 构造路由
func New(cfg *config.Manager, st *store.Store, adminToken string, cfgDir, dataDir string) *Server {
	bootT := time.Now()
	bootMark := func(label string) {
		if os.Getenv("PIVOTPATH_BOOT_TRACE") != "1" {
			return
		}
		now := time.Now()
		log.Printf("[boot] %s %dms", label, now.Sub(bootT).Milliseconds())
		bootT = now
	}
	constructStart := time.Now()
	constructMark := func(name string) {
		if os.Getenv("PIVOTPATH_BOOT_TRACE") == "1" {
			log.Printf("[boot] httpapi.construct.%s %dms", name, time.Since(constructStart).Milliseconds())
		}
	}
	llmM := llm.NewManager(st.DB, cfg)
	constructMark("llm")
	// r10：统一运行时 prompt 来源 —— CompleteJSON 也优先读 prompt_versions active body
	//（整份 slot JSON），无行/空 body/坏 JSON 回退 config/prompts 文件；admin 发布后缓存失效。
	llmM.SetPromptResolver(runtimecfg.Resolver(st.DB))
	llmM.SetDataDir(dataDir)           // v3.5.1：真实调用留证 data/llm_logs（body/res 成对 + curl 复现）
	traceSt := trace.NewStore(dataDir) // v3.5.2：数据动线 data/traces（步骤树含 code_ref）
	llmM.Traces = traceSt              // llm 层自动开账（业务代码零改动全链路覆盖）
	// commerce/cfgver/deepdig 构造都要查 DB；串行在 Neon 冷连接下比并发更稳（并发会同时开多条连接）。
	cm := commerce.NewFromConfig(st.DB, cfg)
	constructMark("commerce")
	cfgVer := cfgver.New(st.DB, cfg)
	constructMark("cfgver")
	stamp := cfgVer.Stamp
	llmM.VersionStamp = stamp // v3.5.1：每条 llm_calls 记账带生效配置版本 id（每场成本核算锚点）
	bank := qbank.New(st.DB)
	ttsSvc := tts.New(st.DB, cfg)
	asrSvc := asr.New(st.DB, cfg)
	ttsSvc.VersionStamp = stamp // 语音账本同锚点（冲刺包云轨按版本核算）
	asrSvc.VersionStamp = stamp
	indSvc := industry.New(st.DB, cfg, llmM)
	constructMark("services")
	digSvc := deepdig.New(st.DB, cfg, llmM) // v4.0：圆桌域内嵌于深挖服务（同 DB/配置/LLM 管理器）
	bootMark("httpapi.construct")
	s := &Server{
		Cfg: cfg, Store: st,
		Accounts:   account.New(st.DB),
		Commerce:   cm,
		Dig:        digSvc,
		Growth:     growth.New(st.DB, cfg, llmM),
		IV:         interview.New(st.DB, cfg, llmM, bank, ttsSvc, asrSvc, dataDir),
		Bank:       bank,
		Campaign:   campaign.New(st.DB),
		Industry:   indSvc,
		Ops:        ops.New(st.DB, cfg),
		CfgVer:     cfgVer, // v3.5.1：配置版本中心（快照/一键启用/成本归因）
		TTSSvc:     ttsSvc,
		ASRSvc:     asrSvc,
		Traces:     traceSt,                             // v3.5.2：数据动线（admin 动线面板）
		LLM:        llmM,                                // v3.9.6：资产工坊（/api/assets/run 按槽位直调）
		Roundtable: digSvc.Roundtable,                   // v4.0：圆桌评审域（与深挖同 DB/配置/LLM 管理器）
		Writeback:  writeback.New(st.DB, st, llmM, cfg), // v4.5：回写管线
		Directions: directions.New(st.DB, st, llmM),     // v4.5：方向实体
		Ledger:     ledger.New(st.DB),                   // r10：brag 账本（episodes/周整理/成长动作）
		Jobs:       jobs.New(st.DB),                     // r21：岗位发现 + H-1B 公开历史
		AdminToken: adminToken,
		CfgDir:     cfgDir,
		DataDir:    dataDir,
		AuthMailer: notify.FromEnv(), // r70：RESEND_API_KEY + NOTIFY_FROM 未配置时为 nil（验证码写日志）
		mux:        http.NewServeMux(),
	}
	bootMark("httpapi.server")
	s.Admin2 = admin2.New(st.DB)
	// v9.15.3：模型库/绑定/全局默认表与列在启动时补齐（旧库升级后，第一次 LLM 调用前就要有 api_key 列，
	// 否则 resolveRoute 的 SELECT 会失败并静默回退旧配置 → 用户绑定「看起来没生效」）。
	if !s.modelTablesReadyQuick() {
		s.ensureModelTables()
	}
	bootMark("httpapi.model_tables")
	// 启动自检移到 listen 后（会按槽位查 DB，不应阻塞端口）。
	// v9.15.2：5 张事实表回填 + 角色矩阵（best-effort，不阻塞启动）
	bootMark("httpapi.analytics_seed")
	s.GrowthOS = growthos.New(st.DB, llmM)
	if box, berr := secretbox.Load(dataDir); berr == nil {
		s.GrowthOS.Secrets = box
	}
	s.Payment = payment.New(st.DB, func() map[string]payment.SKU {
		out := map[string]payment.SKU{}
		var doc struct {
			Table []struct {
				ID       string  `json:"id"`
				Name     string  `json:"name"`
				Kind     string  `json:"kind"`
				Period   string  `json:"period"`
				PriceNum float64 `json:"price_num"`
				Market   string  `json:"market"`
			} `json:"table"`
		}
		if err := json.Unmarshal(cfg.Server().Pricing, &doc); err != nil {
			return out
		}
		for _, t := range doc.Table {
			out[t.ID] = payment.SKU{ID: t.ID, Name: t.Name, PriceNum: t.PriceNum, Kind: t.Kind,
				Period: t.Period, Market: t.Market}
		}
		return out
	})
	s.Payment.WebhookSecret = func() string { return os.Getenv("STRIPE_WEBHOOK_SECRET") }
	// v6.4 Apple IAP：根证书/开发模式/商品映射全部走环境变量（密钥与证书不进仓库）
	appleBundle := os.Getenv("APPLE_BUNDLE_ID")
	if appleBundle == "" {
		appleBundle = "com.notetooffer.app"
	}
	appleCfg := applepay.Config{BundleID: appleBundle}
	// r71：App Store Server API 凭据（IAP 是否「已配置」的闸；本服务不调用 Server API）。
	appleCfg.IssuerID = os.Getenv("APPLE_ISSUER_ID")
	appleCfg.KeyID = os.Getenv("APPLE_KEY_ID")
	appleCfg.PrivateKey = os.Getenv("APPLE_PRIVATE_KEY")
	if appleCfg.PrivateKey == "" {
		if p := os.Getenv("APPLE_PRIVATE_KEY_FILE"); p != "" {
			if b, rerr := os.ReadFile(p); rerr == nil {
				appleCfg.PrivateKey = string(b)
			}
		}
	}
	if pemPath := os.Getenv("APPLE_ROOT_CERTS_PEM"); pemPath != "" {
		if b, rerr := os.ReadFile(pemPath); rerr == nil {
			appleCfg.RootPEM = b
		}
	}
	appleCfg.AllowUnverified = os.Getenv("APPLE_IAP_ALLOW_UNVERIFIED") == "1"
	if raw := os.Getenv("APPLE_IAP_PRODUCTS"); raw != "" {
		m := map[string]string{}
		for _, pair := range strings.Split(raw, ",") {
			if kv := strings.SplitN(strings.TrimSpace(pair), "=", 2); len(kv) == 2 {
				m[kv[0]] = kv[1]
			}
		}
		if len(m) > 0 {
			appleCfg.Products = m
		}
	}
	s.Apple = applepay.New(appleCfg, s.Payment, st.DB)
	s.CIE = contentintel.New(st.DB)
	s.OSPlan = opsplan.New(st.DB)
	if !s.opsPlanTablesReadyQuick() {
		_ = s.OSPlan.EnsureSchema() // 新库必须同步建表；生产已有表时跳过 4 条 DDL
	}
	go func() {
		t := time.NewTicker(60 * time.Second)
		defer t.Stop()
		for range t.C {
			_, _ = s.OSPlan.Tick(context.Background())
		}
	}()
	s.CIE.LLM = llmM
	bootMark("httpapi.payment_apple_content")
	s.Student = student.New(st.DB, llmM, s.ParamLookup)
	s.Entitlements = entitlements.New(st.DB)
	// r69：P1/P2/关键词/面试报告先读账号当前 SKU 的 model_policy，再回落原节点/全局链。
	llmM.SetModelPolicyResolver(s.Entitlements.ModelPolicyFor)
	// r45a：教练 v2 —— 一条 brag 一个 thread、多版本、旧 notes_coach_cards 双写/回填。
	s.BragCoach = bragcoach.New(st.DB, llmM, s.Entitlements)
	s.BragDigest = bragcoach.NewDigest(st.DB, llmM, s.Entitlements)
	// 记录当前生效模型名（审计/排查用；不影响调用）。
	s.BragCoach.ModelOf = func(slot string) string {
		_, model, _ := s.effectiveLLMRoute(slot)
		return model
	}
	bootMark("httpapi.entitlements_backfill")
	s.Invite = invite.New(st.DB)
	s.Jobs.LLM = llmM // r21：JOB_SOURCE_DISCOVERY_EN 自动推荐岗位源
	s.Resume = resume.New(st.DB, llmM, cfg, dataDir)
	s.Resume.Ent = s.Entitlements
	// r37：学生评审/重写独立表/槽位；不注册普通 P1/P2，不写普通表。
	s.StudentResume = studentresume.New(st.DB, llmM)
	if err := studentresume.EnsureSchema(st.DB); err != nil {
		log.Printf("[seed] studentresume schema: %v", err)
	}
	bootMark("httpapi.student_resume_schema")
	// r19：v7.1 服务端埋点——resume 域（快照/P1/P2/整理/变体/方向/体检）在真实业务成功/失败点
	// 通过钩子上报；事件白名单见 analytics.EventNames，属性只放 ID/枚举/计数/时长。
	s.Resume.Emit = func(name, accountID string, props map[string]any) {
		_ = analytics.Record(st.DB, accountID, "", name, props, time.Now())
	}
	bootMark("httpapi.ensure_v71_config")
	// v7.1 r28：旧库评审资产安全回填（rewrite_runs.new_history_id + review_runs P1；
	// variant 继承父资产）。幂等、不覆盖已有；失败只告警，不阻塞启动。
	bootMark("httpapi.review_assets_backfill")
	bootMark("httpapi.runtime_prompt_slots")
	// r72：岗位公司种子（500 家）文件；后台导入不阻塞启动。
	s.Jobs.SeedFile = filepath.Join(cfgDir, "jobs", "seed_companies.json")
	s.Jobs.CatalogSeedFile = filepath.Join(cfgDir, "jobs", "catalog_seed.ndjson.gz")
	s.Student.DevVerifyCode = os.Getenv("STUDENT_VERIFY_DEV") == "1"
	if sender := notify.FromEnv(); sender != nil {
		s.Student.Mailer = sender
		s.Student.Logger = func(msg string) { log.Printf("[notify] %s", msg) }
	}
	s.School = school.New(st.DB)
	s.routes()
	s.routesAuth()
	s.routesAdmin()
	s.routesAdminFinal() // v9.15.2：后台最终重构（6 域 + 旧 URL 301）
	s.routesPromptLab()  // v3.12.0：提示词优化管理台（admin 第 8 个 tab 的数据接口）
	s.routesCommerce()
	s.routesInvite() // r17：邀请制灰度（/api/invite/* + /api/admin/invites）
	s.routesResumeV71()
	s.routesResumeV71More()
	s.routesTailor()       // r45e：投递版 1+1（独立权益/槽位/表，不覆盖 master）
	s.routesMerge()        // r10：证据合并（B001）+ capture_usage
	s.routesBragOrganize() // r16：整理进简历（Brag 素材整理）
	s.routesLedger()       // r10：brag 账本（episodes / weekly digests / growth actions）
	s.routesJobs()         // r21：岗位发现（公开 ATS）+ H-1B 公开历史 + 后台管理
	s.routesDeepDig()
	s.routesReview() // v5.0：评审报告（编辑模块数据源）
	s.routesV51()    // v5.1：方向探索 + 弹药库/盘点/教练卡
	s.routesBragCoach()
	s.routesBragDigest()            // r45a：随手记「问教练」v2（旧 /api/coach/* 保留兼容）
	s.routesV50()                   // v5.0 W8：模板选择持久化
	s.routesV50Review()             // v5.0 W3/W4：卡追问 + 整合随手记
	s.routesRoundtable()            // v4.0：圆桌评审路由组（直播/纪要/角色卡/润色/方向/埋点）
	s.routesScreening()             // v4.2 D13：投递预演路由组（启动/状态/可预演对象列表）
	s.routesV45()                   // v4.5：随手记/时间线/方向/合规路由组（MASTER-42 04 §4.2）
	s.routesLegal()                 // r70：上架合规静态页 /legal/privacy + /legal/terms
	s.Writeback.Start()             // v4.5 D7：回写消费器 4s 轮询（三进两出）
	s.routesScore()                 // v3.10.0：赋分体系 + 1+1 生成动线
	s.routesResume()                // v3.9.15：简历草稿（粘贴即时落库+指纹）与文件解析
	s.routesAssets()                // v3.9.6：资产工坊（九槽位接线）
	s.routesAdmin2()                // v6.0 W3：Admin Console 2.0（配置/实验/LLM/指标）
	s.routesAdminConfigCenter()     // v7.1：config_items 草稿发布/回滚 + P2 Input Map + Prompt body
	s.routesAdminConfigCenterPage() // v7.1：SKU 页配置中心卡片表单动作
	bootMark("httpapi.admin2_seed")
	s.routesGrowthOS()           // v6.0 W2：Growth OS（CRM/内容/待办/收件箱）
	s.routesPayment()            // v6.2：支付层（报价/下单/退款/优惠券/webhook）
	s.routesBilling()            // r132：Creem Web 订阅（checkout + 签名 webhook）
	s.routesWorkflowGraph()      // v9.6：工作流数据流图（字段级/可折叠/提示词）
	s.routesV904()               // v9.0.4 统一 IA：内容中心 + 设置 + 旧 URL 301
	s.routesOpsPlan()            // v9.2：运营计划编排
	s.routesGrowthAccountsPage() // v9.1：Reddit 账号连接/测试帖页面
	s.routesContent()            // v8.0：Content Intelligence Engine（内容雷达）
	s.routesApplePay()           // v6.4：Apple 内购（StoreKit 2 验签 + 通知 V2）
	s.routesStudent()            // v6.0 W1：学生端（/api/student/*）
	s.routesStudentResumeV2()    // r37：学生评审/重写独立 v2（不碰旧 /api/student/resume）
	s.routesSchool()             // v6.0 W1：学校 Console（/api/school/* + /school/* 页面）
	s.routesGrowth()
	s.routesInterview()
	s.routesCampaign()
	bootMark("httpapi.routes")
	s.Industry.StartDaily(context.Background()) // v3.5：行业 AI 日更心跳（每小时 tick）
	bootMark("httpapi.background")
	return s
}

func (s *Server) opsPlanTablesReadyQuick() bool {
	var n int
	return s.Store.DB.QueryRow(`SELECT COUNT(*) FROM ops_plans`).Scan(&n) == nil
}

// modelTablesReadyQuick 只判断模型表/全局默认是否已存在；存在就把完整 seed 推迟到 warmup。
func (s *Server) modelTablesReadyQuick() bool {
	var models, global int
	err := s.Admin2.DB.QueryRow(`SELECT
		(SELECT COUNT(*) FROM wf_models),
		(SELECT COUNT(*) FROM wf_global_default)`).Scan(&models, &global)
	return err == nil && models > 0 && global > 0
}

// StartPostListenWarmup 把非关键、可重复的种子/回填放到 listen 之后异步执行。
// 安全前提：
//   - DB schema / 运行时 config / prompt 槽位 / 学生线 schema 已在 New 内同步完成；
//   - 这些任务只补历史数据或后台页面数据，业务请求有懒回填/embed fallback，不依赖它们先完成。
func (s *Server) StartPostListenWarmup() {
	go func() {
		warm := func(label string, fn func() error) {
			t := time.Now()
			err := fn()
			if os.Getenv("PIVOTPATH_BOOT_TRACE") == "1" {
				log.Printf("[boot] warmup.%s %dms err=%v", label, time.Since(t).Milliseconds(), err)
			} else if err != nil {
				log.Printf("[warmup] %s: %v", label, err)
			}
		}
		warm("commerce_legacy_sku", func() error {
			commerce.MigrateLegacySKUs(s.Store.DB)
			return nil
		})
		warm("cfgver_init", func() error {
			s.CfgVer.Init()
			return nil
		})
		warm("deepdig_recover", func() error {
			s.Dig.RecoverOrphans()
			return nil
		})
		warm("industry_seed", func() error {
			s.Industry.SeedIfEmpty()
			return nil
		})
		warm("opsplan_schema", func() error {
			return s.OSPlan.EnsureSchema()
		})
		warm("model_tables", func() error {
			s.ensureModelTables()
			return nil
		})
		warm("student_prompt_slots", func() error {
			_, err := studentresume.EnsurePromptSlots(s.Store.DB)
			return err
		})
		warm("v71_config", func() error {
			s.Resume.EnsureV71Config()
			return nil
		})
		warm("runtime_prompt_slots", func() error {
			if _, err := s.Resume.EnsureRuntimePromptSlots(); err != nil {
				return err
			}
			_, err := s.Resume.UpgradeRuntimePromptDefaults()
			return err
		})
		warm("billing_tables", func() error {
			s.ensureBillingTables()
			return nil
		})
		warm("llm_route_selfcheck", func() error {
			if s.LLM != nil {
				s.LLM.LogRouteSelfCheck()
			}
			return nil
		})
		warm("qbank_seeds", func() error {
			_, err := s.Bank.ImportSeeds(filepath.Join(s.CfgDir, "qbank_seeds"))
			return err
		})
		warm("analytics_backfill", func() error {
			if err := analytics.Backfill(s.Store.DB); err != nil {
				return err
			}
			return analytics.EnsureRoles(s.Store.DB)
		})
		warm("review_assets_backfill", func() error {
			_, err := s.Resume.BackfillReviewAssets()
			return err
		})
		warm("bragcoach_backfill", func() error {
			_, err := s.BragCoach.Backfill()
			return err
		})
		warm("admin2_seed", func() error {
			if _, err := s.Admin2.SeedPromptVersions(filepath.Join(s.CfgDir, "prompts")); err != nil {
				return err
			}
			s.Admin2.EnsureP2InputMapSeed()
			_, err := s.Admin2.BackfillPromptBodies(filepath.Join(s.CfgDir, "prompts"))
			return err
		})
		warm("osplan_templates", func() error {
			if _, err := s.OSPlan.EnsureTemplates(); err != nil {
				return err
			}
			_, err := s.OSPlan.EnsureDefaultPlans()
			return err
		})
		warm("content_sources", func() error {
			_, err := s.CIE.EnsureRecommendedSources()
			return err
		})
	}()
}

func (s *Server) routes() {
	m := s.mux
	m.HandleFunc("GET /api/health", s.handleHealth)
	m.HandleFunc("GET /api/version", s.handleVersion)

	// 根路径友好提示（本服务是纯 API 后端，无网页前端；浏览器直开 / 不再是裸 404）
	m.HandleFunc("GET /{$}", s.handleRoot)
	m.HandleFunc("GET /api/{$}", s.handleRoot)

	// 下发区配置（客户端 ETag 缓存；两区制红线：只下发 flow/copy）
	m.HandleFunc("GET /api/config/public", s.handleConfigPublic)

	// v4：行业风向（公开；首页焦虑感数据源：行业均分 + 招裁动态轮播）
	m.HandleFunc("GET /api/industry/brief", s.handleIndustryBrief)

	// v3.5：运营后台页（自包含 HTML；数据接口在 admin 鉴权路由组）
	// v9.0.3：/admin = 统一运营后台首页；旧版 admin UI 移到 /admin/legacy
	m.HandleFunc("GET /admin", s.handleAdminHome)
	m.HandleFunc("GET /admin/{$}", s.handleAdminHome)

	// M1-C：admin 路由组。M3：/api/interview/* 已接入。
}

// Handler 暴露给 main
func (s *Server) Handler() http.Handler {
	return s.withCORS(s.withBase(s.wrapBodyLimit(s.mux))) // r134：CORS 最外层（预检先行），其次请求体上限
}

// withBase 基础中间件：日志 + 每请求配置热更探测
// v5.0 hotfix（2026-11-08）：日志打全——补 HTTP 状态码 + 账号（用户实测排障时
// 旧日志只有路径+耗时，200/404 无法区分、哪台设备不可知，一屏日志反复翻）
type accLogKey struct{}

type accLogHolder struct{ email string }

func setReqLogAcc(r *http.Request, acc *account.Account) {
	if h, ok := r.Context().Value(accLogKey{}).(*accLogHolder); ok && acc != nil {
		h.email = acc.Email
	}
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(code int) {
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}

// normalizeLegacyQuery v5.0.1：旧 iOS 把 query 的 "?" 编码成 %3F 塞进 path（roundtable%3Fcursor=21），
// Go 解码后 Path 里出现 "?" → ServeMux 404。此垫片把 path 中的 "?query" 还原成 RawQuery；
// 正常请求（RawQuery 非空）不受影响。下个客户端版本发布后可删除。
func normalizeLegacyQuery(r *http.Request) bool {
	if r.URL == nil || r.URL.RawQuery != "" {
		return false
	}
	p, q, ok := strings.Cut(r.URL.Path, "?")
	if !ok || q == "" {
		return false
	}
	r.URL.Path = p
	r.URL.RawQuery = q
	r.URL.RawPath = ""
	r.RequestURI = p + "?" + q
	return true
}

func (s *Server) withBase(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// v5.0.1 旧客户端兼容（2026-11-08 实机排障）：旧版 iOS 用 appendingPathComponent 拼 query，
		// 把 "?cursor=21" 编码成 "%3Fcursor=21" 塞进 path → ServeMux 404、直播永不加载。
		// 新客户端已改 requestURL（query 走 URLComponents）；此垫片只救未升级的旧安装包，下个版本删。
		normalizeLegacyQuery(r)
		start := time.Now()
		id := s.reqID.Add(1)
		h := &accLogHolder{}
		sr := &statusRecorder{ResponseWriter: w, status: 200}
		next.ServeHTTP(sr, r.WithContext(context.WithValue(r.Context(), accLogKey{}, h)))
		if r.URL.Path != "/api/health" { // 健康检查不刷日志
			log.Printf("#%d %s %s → %d %s acct=%s", id, r.Method, r.URL.RequestURI(), sr.status, time.Since(start).Round(time.Millisecond), h.email)
		}
	})
}

/* ---------- 基础端点 ---------- */

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	s.Cfg.MaybeReload()
	WriteJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"service": "pivotpath-server",
		"version": version.Version,
		"time":    time.Now().Format(time.RFC3339),
	})
}

func (s *Server) handleVersion(w http.ResponseWriter, r *http.Request) {
	s.Cfg.MaybeReload()
	WriteJSON(w, http.StatusOK, map[string]any{
		"version": version.Version,
		"commit":  version.Commit,
		"schema":  "v3",
	})
}

// handleRoot 根路径说明（浏览器打开 http://127.0.0.1:18080 看到的就是它）
func (s *Server) handleRoot(w http.ResponseWriter, r *http.Request) {
	// 浏览器直接访问根路径 → 跳转运营后台（浏览器导航必带 Accept: text/html；curl/程序访问不受影响）
	if strings.Contains(r.Header.Get("Accept"), "text/html") {
		http.Redirect(w, r, "/admin", http.StatusFound)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"service": "pivotpath-server",
		"version": version.Version,
		"hint":    "这是 API 后端。运营后台（网页控制台）= http://127.0.0.1:18080/admin（配置中心/版本管理/成本核算/提示词库/动线追踪）；产品 UI = iOS App：用 Xcode 打开 ios/PivotPath.xcodeproj 运行即可看到。",
		"admin":   "/admin",
		"endpoints": []string{
			"GET  /api/health",
			"GET  /api/version",
			"GET  /api/config/public",
			"GET  /api/industry/brief",
			"POST /api/auth/register | /api/auth/login",
			"POST /api/auth/device（v3.9.6 设备号直连 · 首启免注册）",
			"POST /api/assets/run（v3.9.6 资产工坊 · 九槽位）",
			"POST /api/deepdig/start",
			"GET  /api/today",
			"POST /api/interview/sessions",
			"GET  /api/campaign/package",
			"GET  /admin（运营后台控制台）",
		},
		"tutorial": "详见包内《README-手把手启动教程.md》《iOS-零基础手把手教程.md》与《运营后台使用手册.md》",
	})
}

func (s *Server) handleConfigPublic(w http.ResponseWriter, r *http.Request) {
	s.Cfg.MaybeReload()
	// v6.0：配置中心版本进下发区（客户端可见 cfg_* 戳；ETag 同时拼版本，
	// 否则文件未变但参数已发布时客户端会因 304 拿不到新版本号）。
	cfgVersion := "cfg_bootstrap"
	if s.Admin2 != nil {
		cfgVersion = s.Admin2.Version()
	}
	etag := s.Cfg.ETag() + "|" + cfgVersion
	if inm := r.Header.Get("If-None-Match"); inm != "" && inm == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("ETag", etag)
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	var doc map[string]any
	if err := json.Unmarshal(s.Cfg.PublicBytes(), &doc); err != nil {
		_, _ = w.Write(s.Cfg.PublicBytes())
		return
	}
	doc["cfg_version"] = cfgVersion
	out, err := json.Marshal(doc)
	if err != nil {
		_, _ = w.Write(s.Cfg.PublicBytes())
		return
	}
	_, _ = w.Write(out)
}
