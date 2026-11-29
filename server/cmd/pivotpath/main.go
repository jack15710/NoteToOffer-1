// pivotpath-server v3 —— PivotPath 简历深挖 + 模拟面试一体化后端。
// 架构铁律：单一用户（账号串联资产）· 原子操作（事务化）· 数据统一（服务端唯一 source of truth）· 前后端分离。
// M1 范围：账号系统 + 配置三层热更 + admin 核心 + mock 购买解锁（真实 IAP 接入前）+ 信封规范。
package main

import (
	"crypto/rand"
	"encoding/hex"
	"flag"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"pivotpath/server/internal/admin2"
	"pivotpath/server/internal/config"
	"pivotpath/server/internal/growthos"
	"pivotpath/server/internal/httpapi"
	"pivotpath/server/internal/pdfdoc"
	"pivotpath/server/internal/store"
	"pivotpath/server/internal/student"
	"pivotpath/server/internal/version"
)

func main() {
	addr := flag.String("addr", envOr("PIVOTPATH_ADDR", "127.0.0.1:18080"), "监听地址")
	cfgDir := flag.String("config", envOr("PIVOTPATH_CONFIG", "config"), "配置目录（server.json/public.json/prompts/）")
	dataDir := flag.String("data", envOr("PIVOTPATH_DATA", "data"), "数据目录（SQLite 文件 / admin token）")
	dbDriver := flag.String("db-driver", envOr("DB_DRIVER", store.DriverSQLite), "数据库驱动：sqlite|postgres（postgres 用 DATABASE_URL）")
	seedMode := flag.String("seed", envOr("PIVOTPATH_SEED", "auto"), "demo 种子：auto（库空才种）| off")
	flag.Parse()

	log.Printf("[pivotpath-server] %s starting: addr=%s config=%s data=%s db_driver=%s", version.Version, *addr, *cfgDir, *dataDir, *dbDriver)

	bootTrace := os.Getenv("PIVOTPATH_BOOT_TRACE") == "1"
	bootStart := time.Now()
	lastMark := bootStart
	bootMark := func(label string) {
		if !bootTrace {
			return
		}
		now := time.Now()
		log.Printf("[boot] %s %dms", label, now.Sub(lastMark).Milliseconds())
		lastMark = now
	}

	cfg, err := config.New(*cfgDir)
	if err != nil {
		log.Fatalf("config load: %v", err)
	}
	bootMark("config.load")
	log.Printf("[config] loaded: slots=%d fragments=%d etag=%.12s",
		len(cfg.Slots()), len(cfg.Fragments()), cfg.ETag())
	// r117：嵌入 CJK 字体（Noto Sans SC）。缺失时退回 STSong-Light（不阻塞启动）。
	fontPath := filepath.Join(*cfgDir, "fonts", "NotoSansSC.ttf")
	if _, statErr := os.Stat(fontPath); statErr != nil {
		if _, e2 := os.Stat("onekey/config/fonts/NotoSansSC.ttf"); e2 == nil {
			fontPath = "onekey/config/fonts/NotoSansSC.ttf"
		}
	}
	if err := pdfdoc.LoadCJKFont(fontPath); err != nil {
		log.Printf("[pdf] CJK 字体未加载（将退回 STSong-Light）: %v", err)
	} else {
		log.Printf("[pdf] CJK 字体已加载: Noto Sans SC（子集嵌入，%.1fMB）", float64(17772300)/1024/1024)
	}
	bootMark("pdf.font")

	// DB_DRIVER=sqlite（默认，现有行为不变）| postgres（Neon：DATABASE_URL + sslmode=require）。
	st, err := store.Open(*dataDir+"/pivotpath.db",
		store.WithDriver(*dbDriver),
		store.WithDSN(os.Getenv("DATABASE_URL")),
	)
	if err != nil {
		log.Fatalf("store open: %v", err)
	}
	defer st.Close()
	bootMark("store.open")
	log.Printf("[store] driver=%s", st.Driver())

	// v9.15.2：demo 种子默认关闭（demo 数据不许混生产）；需演示时显式 PIVOTPATH_SEED_DEMO=1。
	seedDemo := os.Getenv("PIVOTPATH_SEED_DEMO") == "1"
	if *seedMode != "off" && seedDemo {
		var n int
		_ = st.DB.QueryRow(`SELECT COUNT(1) FROM student_profiles`).Scan(&n)
		if n == 0 {
			if rep, serr := student.SeedDemo(st.DB); serr != nil {
				log.Printf("[seed] demo tenant 失败（不影响启动）: %v", serr)
			} else {
				log.Printf("[seed] %s", rep)
			}
		}
	}

	bootMark("seed.demo")

	// v6.0 Sprint 0：后台 2.0 契约种子（配置参数/指标与事件字典/LLM 档案/示例实验），幂等。
	// PIVOTPATH_SEED=off 是生产明确关闭 seed 的模式：跳过 admin2 种子（数据已存在；Web/后台读不受影响）。
	adminSvc := admin2.New(st.DB)
	if *seedMode != "off" {
		if seeded, serr := adminSvc.SeedAll(); serr != nil {
			log.Printf("[seed] admin2 失败（不影响启动）: %v", serr)
		} else {
			log.Printf("[seed] admin2: params=%v metrics=%v events=%v profiles=%v experiments=%v",
				seeded["params"], seeded["metrics"], seeded["events"], seeded["llm_profiles"], seeded["experiments"])
		}
	} else {
		log.Printf("[seed] admin2 skipped (PIVOTPATH_SEED=off)")
	}

	bootMark("seed.admin2")

	// v6.0 Sprint 0：Growth OS demo 种子（仅演示模式；生产默认不种）
	if seedDemo {
		_, _ = st.DB.Exec(`DELETE FROM kv WHERE key=?`, "demo.cleanup.v1")
		if err := growthos.New(st.DB, nil).SeedDemo(); err != nil {
			log.Printf("[seed] growth demo 失败（不影响启动）: %v", err)
		} else {
			log.Printf("[seed] growth demo ok")
		}
	} else if *seedMode != "off" {
		// 清掉可能残留的 demo 行（生产列表不得混 demo；只删明确 demo 前缀）。
		// PIVOTPATH_SEED=off 是运维明确关闭 seed 的模式，不再跑 4 条 DELETE。
		// 成功后打 marker，后续冷启动不再跑 4 条 DELETE（Neon 上每条都是一次 RTT）。
		var cleaned string
		_ = st.DB.QueryRow(`SELECT value FROM kv WHERE key=?`, "demo.cleanup.v1").Scan(&cleaned)
		if cleaned != "1" {
			for _, q := range []string{
				`DELETE FROM ops_tasks WHERE id LIKE 'demo\_%' ESCAPE '\' OR campaign_id LIKE 'demo\_%' ESCAPE '\'`,
				`DELETE FROM growth_campaigns WHERE id LIKE 'demo\_%' ESCAPE '\'`,
				`DELETE FROM growth_contacts WHERE id LIKE 'demo\_%' ESCAPE '\'`,
				`DELETE FROM content_candidates WHERE id LIKE 'demo\_cv\_%' ESCAPE '\'`,
			} {
				_, _ = st.DB.Exec(q)
			}
			_, _ = st.DB.Exec(`INSERT INTO kv(key,value) VALUES(?,?)
				ON CONFLICT(key) DO UPDATE SET value=excluded.value`, "demo.cleanup.v1", "1")
		}
	}

	bootMark("seed.growth")

	// prompt 版本注册（65 个文件）移到 listen 后 warmup；运行时读取有 embed fallback。

	bootMark("seed.prompts")

	adminToken, err := loadOrCreateAdminToken(*dataDir)
	if err != nil {
		log.Fatalf("admin token: %v", err)
	}

	bootMark("admin.token")

	srv := httpapi.New(cfg, st, adminToken, *cfgDir, *dataDir)
	bootMark("httpapi.new")

	httpSrv := &http.Server{
		Addr:              *addr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	ln, lerr := net.Listen("tcp", *addr)
	if lerr != nil {
		log.Fatalf("listen: %v", lerr)
	}
	bootMark("listen")
	go func() {
		if err := httpSrv.Serve(ln); err != nil && err != http.ErrServerClosed {
			log.Fatalf("listen: %v", err)
		}
	}()
	log.Printf("[listen] http://%s (health: /api/health)", *addr)
	if bootTrace {
		log.Printf("[boot] total %dms", time.Since(bootStart).Milliseconds())
	}

	// listen 之后才启动后台任务/预热，确保端口先可用；这些任务只做抓取、清理、历史回填或后台页面数据。
	srv.IV.StartIdleSweeper()
	srv.Jobs.StartDailyIngest()
	srv.Resume.StartInterruptedSweep()
	srv.Jobs.StartSeedImport()
	srv.Jobs.StartProbeScheduler()
	srv.Jobs.InterruptRunningBatches()
	srv.Jobs.StartDirectionTagBackfill()
	srv.Jobs.StartCatalogImport()
	srv.Jobs.StartDailyCacheRefresh()
	srv.StartPostListenWarmup()
	bootMark("background.start")

	// 优雅退出
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	<-stop
	log.Println("[shutdown] signal received")
	_ = httpSrv.Close()
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// loadOrCreateAdminToken admin 鉴权 token（coldstart 模式）：
// 优先环境变量 PIVOTPATH_ADMIN_TOKEN；否则首启生成 data/admin-token.txt（0600），二次启动复用。
func loadOrCreateAdminToken(dataDir string) (string, error) {
	if t := os.Getenv("PIVOTPATH_ADMIN_TOKEN"); t != "" {
		return t, nil
	}
	path := filepath.Join(dataDir, "admin-token.txt")
	if b, err := os.ReadFile(path); err == nil {
		if t := strings.TrimSpace(string(b)); t != "" {
			return t, nil
		}
	}
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	t := hex.EncodeToString(b)
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(path, []byte(t+"\n"), 0o600); err != nil {
		return "", err
	}
	log.Printf("[admin] token 已生成: %s（妥善保管）", path)
	return t, nil
}
