// presets.go — 首批 12 个 major preset（09 §6：静态 JSON，先不接 O*NET）。
// 口径纪律：preset 是「专业常见路径」，永远不是「本校数据」；任何页面展示都必须打
// major_preset 标签，禁止伪装 cohort 比例（00 §3、01 §4.3）。
package student

import "strings"

// PresetDirection 单个方向的预设内容。
type PresetDirection struct {
	Title             string   `json:"title"`
	Roles             []string `json:"typical_roles"`
	Keywords          []string `json:"keywords"`           // 证据匹配关键词（中英混合，命中即引用学生原文）
	TypicalCourses    []string `json:"typical_courses"`    // 该方向常见的 3 门课
	TypicalActivities []string `json:"typical_activities"` // 该方向常见的 3 个活动
}

// MajorPreset 一个专业的预设包。
type MajorPreset struct {
	Major      string            `json:"major"`
	Directions []PresetDirection `json:"directions"`
	Courses    []string          `json:"courses"`
	Activities []string          `json:"activities"`
}

// MajorPresets 首批 12 个专业（09 §6 冻结清单）。
var MajorPresets = []MajorPreset{
	{
		Major: "Computer Science",
		Directions: []PresetDirection{
			{Title: "Software Engineering", Roles: []string{"SWE Intern", "Backend Engineer", "New Grad SWE"},
				Keywords:       []string{"代码", "开发", "后端", "前端", "Java", "Python", "C++", "Go", "React", "系统", "Git", "API"},
				TypicalCourses: []string{"Data Structures", "Operating Systems", "Software Engineering"}, TypicalActivities: []string{"Hackathon", "开源项目", "课程大作业"}},
			{Title: "Data / ML Engineering", Roles: []string{"Data Engineer", "ML Engineer", "Data Scientist"},
				Keywords:       []string{"SQL", "数据", "模型", "机器学习", "Python", "pipeline", "ETL", "统计", "训练"},
				TypicalCourses: []string{"Database Systems", "Machine Learning", "Statistics"}, TypicalActivities: []string{"Kaggle 竞赛", "数据竞赛", "实验室研究"}},
			{Title: "Product / TPM", Roles: []string{"APM Intern", "Technical PM", "Product Analyst"},
				Keywords:       []string{"产品", "需求", "用户", "PRD", "项目", "协作", "调研", "社团"},
				TypicalCourses: []string{"Human-Computer Interaction", "Product Management", "Entrepreneurship"}, TypicalActivities: []string{"产品社团", "创业比赛", "校园产品项目"}},
			{Title: "Security / Infrastructure", Roles: []string{"Security Analyst", "SRE Intern", "Cloud Engineer"},
				Keywords:       []string{"安全", "网络", "云", "Linux", "运维", "CTF", "系统", "部署"},
				TypicalCourses: []string{"Computer Security", "Networks", "Cloud Computing"}, TypicalActivities: []string{"CTF 比赛", "安全社团", "云认证"}},
		},
		Courses:    []string{"Data Structures", "Algorithms", "Database Systems", "Operating Systems", "Computer Networks", "Machine Learning"},
		Activities: []string{"Hackathon", "开源贡献", "课程项目", "助教", "编程社团"},
	},
	{
		Major: "Information Systems",
		Directions: []PresetDirection{
			{Title: "Data Analytics", Roles: []string{"Data Analyst", "BI Analyst", "Analytics Intern"},
				Keywords:       []string{"SQL", "数据", "报表", "可视化", "Excel", "Tableau", "Power BI", "指标", "分析"},
				TypicalCourses: []string{"Database Management", "Business Analytics", "Statistics"}, TypicalActivities: []string{"48h 数据分析比赛", "商业分析社团", "课程数据项目"}},
			{Title: "IT Consulting", Roles: []string{"Technology Consultant", "IT Analyst", "Consulting Intern"},
				Keywords:       []string{"咨询", "客户", "方案", "流程", "需求", "PPT", "汇报", "案例"},
				TypicalCourses: []string{"Systems Analysis", "Management Information Systems", "Operations Management"}, TypicalActivities: []string{"咨询案例赛", "商业社团", "企业参访"}},
			{Title: "Product Ops", Roles: []string{"Product Ops", "Business Analyst", "Program Coordinator"},
				Keywords:       []string{"产品", "运营", "项目", "协作", "用户", "需求", "活动"},
				TypicalCourses: []string{"Product Management", "Project Management", "HCI"}, TypicalActivities: []string{"校园产品项目", "创业比赛", "学生组织"}},
			{Title: "Business Analyst", Roles: []string{"Business Analyst", "Systems Analyst", "Reporting Analyst"},
				Keywords:       []string{"流程", "需求", "文档", "分析", "Excel", "SQL", " stakeholder", "测试"},
				TypicalCourses: []string{"Business Process Management", "Data Modeling", "Accounting Information Systems"}, TypicalActivities: []string{"流程优化项目", "ERP 课程项目", "学生组织运营"}},
		},
		Courses:    []string{"Database Management", "Business Analytics", "Systems Analysis", "Statistics", "Python for Business", "Project Management"},
		Activities: []string{"数据分析比赛", "商业案例赛", "学生组织运营", "IT 社团", "企业实习"},
	},
	{
		Major: "Data Science",
		Directions: []PresetDirection{
			{Title: "Data Analytics", Roles: []string{"Data Analyst", "Product Analyst", "Insights Analyst"},
				Keywords:       []string{"SQL", "数据", "分析", "可视化", "指标", "A/B"},
				TypicalCourses: []string{"Statistical Inference", "Data Visualization", "SQL & Data Wrangling"}, TypicalActivities: []string{"数据比赛", "课程分析项目", "数据社团"}},
			{Title: "Machine Learning", Roles: []string{"ML Engineer", "Research Assistant", "Applied Scientist Intern"},
				Keywords:       []string{"模型", "机器学习", "深度学习", "PyTorch", "训练", "论文", "实验"},
				TypicalCourses: []string{"Machine Learning", "Deep Learning", "Optimization"}, TypicalActivities: []string{"Kaggle", "实验室研究", "论文复现"}},
			{Title: "Data Engineering", Roles: []string{"Data Engineer", "Analytics Engineer", "Platform Intern"},
				Keywords:       []string{"pipeline", "ETL", "数仓", "Spark", "Airflow", "数据", "工程"},
				TypicalCourses: []string{"Data Engineering", "Distributed Systems", "Database Systems"}, TypicalActivities: []string{"数据管道项目", "开源数据工具", "实习"}},
			{Title: "Product / Business", Roles: []string{"Product Analyst", "Growth Analyst", "Strategy Intern"},
				Keywords:       []string{"产品", "增长", "用户", "商业", "策略", "实验"},
				TypicalCourses: []string{"Experimentation", "Business Analytics", "Microeconomics"}, TypicalActivities: []string{"增长分析项目", "创业比赛", "校园产品"}},
		},
		Courses:    []string{"Statistical Inference", "Machine Learning", "Data Visualization", "Database Systems", "Experimentation", "Python"},
		Activities: []string{"Kaggle 竞赛", "数据社团", "课程分析项目", "实验室研究", "实习"},
	},
	{
		Major: "Business Analytics",
		Directions: []PresetDirection{
			{Title: "Business Analyst", Roles: []string{"Business Analyst", "Operations Analyst", "Strategy Analyst"},
				Keywords:       []string{"分析", "流程", "Excel", "SQL", "指标", "汇报", "运营"},
				TypicalCourses: []string{"Business Analytics", "Operations Management", "Financial Analysis"}, TypicalActivities: []string{"商业案例赛", "学生组织运营", "企业项目"}},
			{Title: "Marketing Analytics", Roles: []string{"Marketing Analyst", "Growth Analyst", "CRM Analyst"},
				Keywords:       []string{"营销", "增长", "用户", "campaign", "转化", "社媒"},
				TypicalCourses: []string{"Marketing Analytics", "Consumer Behavior", "Digital Marketing"}, TypicalActivities: []string{"校园营销项目", "社团宣传", "社媒运营"}},
			{Title: "Financial Analytics", Roles: []string{"Financial Analyst", "FP&A Intern", "Risk Analyst"},
				Keywords:       []string{"财务", "建模", "估值", "Excel", "预算", "风险"},
				TypicalCourses: []string{"Corporate Finance", "Financial Modeling", "Accounting"}, TypicalActivities: []string{"金融社团", "估值比赛", "实习"}},
			{Title: "Product Analytics", Roles: []string{"Product Analyst", "Data Analyst", "Insights Intern"},
				Keywords:       []string{"产品", "数据", "SQL", "实验", "指标", "用户"},
				TypicalCourses: []string{"Product Analytics", "Experimentation", "Database Management"}, TypicalActivities: []string{"产品分析项目", "数据比赛", "校园产品"}},
		},
		Courses:    []string{"Business Analytics", "Statistics", "Corporate Finance", "Operations Management", "Database Management", "Marketing Analytics"},
		Activities: []string{"商业案例赛", "数据分析比赛", "金融社团", "学生组织", "企业实习"},
	},
	{
		Major: "Finance",
		Directions: []PresetDirection{
			{Title: "Investment Banking", Roles: []string{"IB Summer Analyst", "M&A Intern", "Coverage Analyst"},
				Keywords:       []string{"估值", "建模", "并购", "财务", "Excel", "PPT", "投行"},
				TypicalCourses: []string{"Corporate Finance", "Valuation", "Financial Accounting"}, TypicalActivities: []string{"金融社团", "估值比赛", "投行实习"}},
			{Title: "Asset Management", Roles: []string{"Research Analyst", "Portfolio Intern", "Equity Research"},
				Keywords:       []string{"股票", "研究", "组合", "投资", "报告", "市场"},
				TypicalCourses: []string{"Investments", "Portfolio Theory", "Macroeconomics"}, TypicalActivities: []string{"投资社团", "股票研究比赛", "学生基金"}},
			{Title: "Corporate Finance", Roles: []string{"FP&A Analyst", "Treasury Intern", "Finance Rotational"},
				Keywords:       []string{"预算", "财务", "成本", "报表", "分析", "Excel"},
				TypicalCourses: []string{"Managerial Accounting", "Financial Planning", "Corporate Finance"}, TypicalActivities: []string{"财务实习", "案例赛", "学生组织财务"}},
			{Title: "Risk / FinTech", Roles: []string{"Risk Analyst", "FinTech Operations", "Compliance Intern"},
				Keywords:       []string{"风险", "合规", "数据", "Python", "金融科技", "模型"},
				TypicalCourses: []string{"Risk Management", "Financial Modeling", "Python for Finance"}, TypicalActivities: []string{"风控项目", "金融科技比赛", "数据实习"}},
		},
		Courses:    []string{"Corporate Finance", "Financial Accounting", "Investments", "Statistics", "Valuation", "Macroeconomics"},
		Activities: []string{"金融社团", "估值比赛", "投资社团", "企业实习", "案例赛"},
	},
	{
		Major: "Accounting",
		Directions: []PresetDirection{
			{Title: "Public Accounting", Roles: []string{"Audit Associate", "Tax Intern", "Assurance Intern"},
				Keywords:       []string{"审计", "会计", "报表", "税务", "合规", "Excel"},
				TypicalCourses: []string{"Intermediate Accounting", "Auditing", "Taxation"}, TypicalActivities: []string{"会计社团", "四大案例赛", "事务所实习"}},
			{Title: "Corporate Accounting", Roles: []string{"Staff Accountant", "GL Accountant", "Finance Analyst"},
				Keywords:       []string{"总账", "对账", "财务", "报表", "成本"},
				TypicalCourses: []string{"Cost Accounting", "Financial Reporting", "Accounting Information Systems"}, TypicalActivities: []string{"财务实习", "学生组织财务", "ERP 项目"}},
			{Title: "Advisory / Consulting", Roles: []string{"Risk Advisory", "Transaction Services", "Consulting Analyst"},
				Keywords:       []string{"咨询", "风控", "尽调", "流程", "客户", "分析"},
				TypicalCourses: []string{"Auditing", "Business Law", "Data Analytics for Accounting"}, TypicalActivities: []string{"案例赛", "咨询社团", "事务所实习"}},
			{Title: "Financial Systems", Roles: []string{"ERP Analyst", "Accounting Systems Analyst", "Data Analyst"},
				Keywords:       []string{"ERP", "系统", "数据", "Excel", "自动化", "报表"},
				TypicalCourses: []string{"Accounting Information Systems", "Data Analytics", "Database Management"}, TypicalActivities: []string{"ERP 课程项目", "自动化报表项目", "数据社团"}},
		},
		Courses:    []string{"Intermediate Accounting", "Auditing", "Taxation", "Cost Accounting", "Accounting Information Systems", "Business Law"},
		Activities: []string{"会计社团", "四大案例赛", "事务所实习", "学生组织财务"},
	},
	{
		Major: "Marketing",
		Directions: []PresetDirection{
			{Title: "Brand Marketing", Roles: []string{"Brand Intern", "Marketing Coordinator", "Assistant PM"},
				Keywords:       []string{"品牌", "内容", "活动", "用户", "传播", "创意"},
				TypicalCourses: []string{"Brand Management", "Consumer Behavior", "Integrated Marketing"}, TypicalActivities: []string{"校园品牌项目", "社团宣传", "广告比赛"}},
			{Title: "Growth / Performance", Roles: []string{"Growth Analyst", "Performance Marketing Intern", "CRM Intern"},
				Keywords:       []string{"增长", "转化", "投放", "数据", "A/B", "渠道"},
				TypicalCourses: []string{"Digital Marketing", "Marketing Analytics", "Experimentation"}, TypicalActivities: []string{"增长项目", "社媒运营", "数据比赛"}},
			{Title: "Content / Social", Roles: []string{"Social Media Intern", "Content Strategist", "Community Manager"},
				Keywords:       []string{"内容", "社媒", "短视频", "文案", "社区", "运营"},
				TypicalCourses: []string{"Content Strategy", "Digital Media", "Public Relations"}, TypicalActivities: []string{"社媒账号运营", "校园媒体", "短视频项目"}},
			{Title: "Market Research", Roles: []string{"Research Analyst", "Consumer Insights Intern", "Strategy Intern"},
				Keywords:       []string{"调研", "用户研究", "访谈", "问卷", "数据", "洞察"},
				TypicalCourses: []string{"Market Research", "Statistics", "Consumer Behavior"}, TypicalActivities: []string{"用户调研项目", "问卷研究", "咨询社团"}},
		},
		Courses:    []string{"Consumer Behavior", "Marketing Analytics", "Digital Marketing", "Market Research", "Brand Management", "Statistics"},
		Activities: []string{"社媒运营", "广告比赛", "校园媒体", "营销社团", "实习"},
	},
	{
		Major: "Economics",
		Directions: []PresetDirection{
			{Title: "Consulting", Roles: []string{"Business Analyst Intern", "Strategy Intern", "Research Assistant"},
				Keywords:       []string{"咨询", "案例", "策略", "分析", "数据", "汇报"},
				TypicalCourses: []string{"Microeconomics", "Econometrics", "Industrial Organization"}, TypicalActivities: []string{"咨询案例赛", "经济研究助理", "商业社团"}},
			{Title: "Data / Policy Analysis", Roles: []string{"Policy Analyst", "Data Analyst", "Research Analyst"},
				Keywords:       []string{"计量", "数据", "政策", "回归", "Stata", "R", "研究"},
				TypicalCourses: []string{"Econometrics", "Statistics", "Public Policy"}, TypicalActivities: []string{"研究助理", "政策调研", "数据项目"}},
			{Title: "Finance", Roles: []string{"Financial Analyst", "Research Intern", "Banking Analyst"},
				Keywords:       []string{"金融", "投资", "市场", "建模", "数据"},
				TypicalCourses: []string{"Financial Economics", "Corporate Finance", "Macroeconomics"}, TypicalActivities: []string{"金融社团", "投资研究", "实习"}},
			{Title: "Product / Operations", Roles: []string{"Product Analyst", "Operations Analyst", "Growth Intern"},
				Keywords:       []string{"产品", "运营", "增长", "数据", "项目"},
				TypicalCourses: []string{"Game Theory", "Operations Research", "Behavioral Economics"}, TypicalActivities: []string{"校园产品项目", "运营实习", "创业比赛"}},
		},
		Courses:    []string{"Microeconomics", "Macroeconomics", "Econometrics", "Statistics", "Game Theory", "Public Policy"},
		Activities: []string{"经济研究助理", "咨询案例赛", "金融社团", "政策调研", "实习"},
	},
	{
		Major: "Psychology",
		Directions: []PresetDirection{
			{Title: "Human Resources", Roles: []string{"HR Intern", "People Ops Intern", "Recruiting Coordinator"},
				Keywords:       []string{"人事", "招聘", "组织", "沟通", "培训", "团队"},
				TypicalCourses: []string{"Industrial/Organizational Psychology", "Research Methods", "Organizational Behavior"}, TypicalActivities: []string{"HR 实习", "学生组织", "培训项目"}},
			{Title: "UX Research", Roles: []string{"UX Research Intern", "User Researcher", "Product Research Assistant"},
				Keywords:       []string{"用户研究", "访谈", "问卷", "实验", "可用性", "产品"},
				TypicalCourses: []string{"Cognitive Psychology", "Research Methods", "HCI"}, TypicalActivities: []string{"用户调研项目", "可用性测试", "实验室研究"}},
			{Title: "Behavioral / Research", Roles: []string{"Research Assistant", "Lab Coordinator", "Data Analyst"},
				Keywords:       []string{"研究", "实验", "统计", "SPSS", "R", "论文", "数据"},
				TypicalCourses: []string{"Statistics", "Experimental Psychology", "Research Methods"}, TypicalActivities: []string{"实验室助理", "论文项目", "心理学社团"}},
			{Title: "Marketing / Consumer Insights", Roles: []string{"Consumer Insights Intern", "Marketing Analyst", "Research Analyst"},
				Keywords:       []string{"消费者", "调研", "营销", "洞察", "数据", "问卷"},
				TypicalCourses: []string{"Consumer Psychology", "Marketing", "Statistics"}, TypicalActivities: []string{"消费者调研", "营销社团", "实习"}},
		},
		Courses:    []string{"Research Methods", "Statistics", "Cognitive Psychology", "I/O Psychology", "Experimental Psychology", "HCI"},
		Activities: []string{"实验室研究助理", "用户调研", "心理学社团", "学生组织", "实习"},
	},
	{
		Major: "Communications",
		Directions: []PresetDirection{
			{Title: "Public Relations", Roles: []string{"PR Intern", "Communications Coordinator", "Media Relations"},
				Keywords:       []string{"公关", "媒体", "传播", "新闻稿", "活动", "品牌"},
				TypicalCourses: []string{"Public Relations", "Media Writing", "Crisis Communication"}, TypicalActivities: []string{"校园媒体", "公关项目", "活动策划"}},
			{Title: "Content / Social Media", Roles: []string{"Social Media Manager", "Content Creator", "Copywriter"},
				Keywords:       []string{"内容", "社媒", "短视频", "文案", "剪辑", "账号"},
				TypicalCourses: []string{"Digital Media", "Content Strategy", "Journalism"}, TypicalActivities: []string{"社媒运营", "校园短视频", "写作社团"}},
			{Title: "Marketing Communications", Roles: []string{"MarCom Intern", "Brand Assistant", "Campaign Coordinator"},
				Keywords:       []string{"营销", "品牌", "campaign", "活动", "传播", "用户"},
				TypicalCourses: []string{"Marketing Communication", "Advertising", "Consumer Behavior"}, TypicalActivities: []string{"广告比赛", "品牌项目", "营销社团"}},
			{Title: "Corporate / Internal Comms", Roles: []string{"Internal Comms Intern", "Corporate Affairs", "HR Comms"},
				Keywords:       []string{"企业", "内部沟通", "写作", "编辑", "组织", "员工"},
				TypicalCourses: []string{"Organizational Communication", "Business Writing", "Public Speaking"}, TypicalActivities: []string{"学生组织宣传", "企业参访", "内刊编辑"}},
		},
		Courses:    []string{"Public Relations", "Media Writing", "Digital Media", "Marketing Communication", "Journalism", "Public Speaking"},
		Activities: []string{"校园媒体", "社媒运营", "广告比赛", "公关社团", "实习"},
	},
	{
		Major: "Biology",
		Directions: []PresetDirection{
			{Title: "Research / Lab", Roles: []string{"Research Assistant", "Lab Technician", "Research Intern"},
				Keywords:       []string{"实验", "研究", "细胞", "分子", "论文", "实验室", "数据"},
				TypicalCourses: []string{"Molecular Biology", "Genetics", "Biochemistry"}, TypicalActivities: []string{"实验室助理", "论文项目", "生物社团"}},
			{Title: "Healthcare / Clinical", Roles: []string{"Clinical Research Coordinator", "Medical Scribe", "Hospital Intern"},
				Keywords:       []string{"临床", "医院", "患者", "志愿", "健康", "护理"},
				TypicalCourses: []string{"Physiology", "Anatomy", "Public Health"}, TypicalActivities: []string{"医院志愿", "临床实习", "健康社团"}},
			{Title: "Biotech / Industry", Roles: []string{"Biotech Intern", "Quality Associate", "Process Intern"},
				Keywords:       []string{"生物技术", "制药", "质量", "工艺", "GMP", "产业"},
				TypicalCourses: []string{"Biotechnology", "Biostatistics", "Organic Chemistry"}, TypicalActivities: []string{"生物科技实习", "产业参访", "iGEM"}},
			{Title: "Data / Bioinformatics", Roles: []string{"Bioinformatics Intern", "Data Analyst", "Research Data Assistant"},
				Keywords:       []string{"数据", "生信", "Python", "R", "统计", "基因组"},
				TypicalCourses: []string{"Bioinformatics", "Biostatistics", "Python"}, TypicalActivities: []string{"生信项目", "数据比赛", "研究助理"}},
		},
		Courses:    []string{"Molecular Biology", "Genetics", "Biochemistry", "Statistics", "Physiology", "Bioinformatics"},
		Activities: []string{"实验室研究助理", "医院志愿", "生物社团", "iGEM", "实习"},
	},
	{
		Major: "Human Resources",
		Directions: []PresetDirection{
			{Title: "Talent Acquisition", Roles: []string{"Recruiting Intern", "Talent Coordinator", "Sourcer"},
				Keywords:       []string{"招聘", "候选人", "面试", "沟通", "渠道", "人才"},
				TypicalCourses: []string{"Human Resource Management", "Organizational Behavior", "Business Communication"}, TypicalActivities: []string{"招聘实习", "学生组织招新", "HR 社团"}},
			{Title: "People Operations", Roles: []string{"People Ops Intern", "HR Generalist", "Onboarding Coordinator"},
				Keywords:       []string{"人事", "运营", "流程", "员工", "培训", "组织"},
				TypicalCourses: []string{"Compensation & Benefits", "HR Analytics", "Employment Law"}, TypicalActivities: []string{"HR 项目", "培训设计", "学生组织"}},
			{Title: "HR Analytics", Roles: []string{"HR Analyst", "People Analytics Intern", "Workforce Analyst"},
				Keywords:       []string{"数据", "分析", "Excel", "SQL", "指标", "人力"},
				TypicalCourses: []string{"HR Analytics", "Statistics", "Database Management"}, TypicalActivities: []string{"人力数据分析项目", "数据比赛", "调研项目"}},
			{Title: "Learning & Development", Roles: []string{"L&D Intern", "Training Coordinator", "Program Assistant"},
				Keywords:       []string{"培训", "课程", "设计", "学习", "项目", "讲师"},
				TypicalCourses: []string{"Training & Development", "Instructional Design", "Psychology"}, TypicalActivities: []string{"培训项目", "工作坊设计", "教育志愿"}},
		},
		Courses:    []string{"Human Resource Management", "Organizational Behavior", "HR Analytics", "Compensation & Benefits", "Employment Law", "Training & Development"},
		Activities: []string{"招聘实习", "学生组织招新", "HR 社团", "培训项目", "实习"},
	},
}

var presetByMajor = func() map[string]MajorPreset {
	m := make(map[string]MajorPreset, len(MajorPresets))
	for _, p := range MajorPresets {
		m[p.Major] = p
	}
	return m
}()

// presetAliases 常见写法归一（大小写/中文名/简写）。
var presetAliases = map[string]string{
	"cs":                   "Computer Science",
	"computer science":     "Computer Science",
	"计算机":                  "Computer Science",
	"计算机科学":                "Computer Science",
	"is":                   "Information Systems",
	"information systems":  "Information Systems",
	"信息系统":                 "Information Systems",
	"ds":                   "Data Science",
	"data science":         "Data Science",
	"数据科学":                 "Data Science",
	"business analytics":   "Business Analytics",
	"商业分析":                 "Business Analytics",
	"finance":              "Finance",
	"金融":                   "Finance",
	"accounting":           "Accounting",
	"会计":                   "Accounting",
	"marketing":            "Marketing",
	"市场营销":                 "Marketing",
	"economics":            "Economics",
	"经济学":                  "Economics",
	"psychology":           "Psychology",
	"心理学":                  "Psychology",
	"communications":       "Communications",
	"communication":        "Communications",
	"传播学":                  "Communications",
	"biology":              "Biology",
	"生物":                   "Biology",
	"human resources":      "Human Resources",
	"hr":                   "Human Resources",
	"人力资源":                 "Human Resources",
}

// PresetFor 查专业预设；未知专业返回 ok=false（调用方走通用兜底，绝不伪造）。
func PresetFor(major string) (MajorPreset, bool) {
	key := normalizeMajor(major)
	if p, ok := presetByMajor[key]; ok {
		return p, true
	}
	return MajorPreset{}, false
}

// normalizeMajor 归一专业名：去空白、小写、别名映射、title 匹配。
func normalizeMajor(s string) string {
	orig := strings.TrimSpace(s)
	lower := lowerASCII(orig)
	if v, ok := presetAliases[lower]; ok {
		return v
	}
	compact := strings.ReplaceAll(strings.ReplaceAll(lower, " ", ""), "\u3000", "")
	if v, ok := presetAliases[compact]; ok {
		return v
	}
	for _, p := range MajorPresets {
		pm := lowerASCII(p.Major)
		if pm == lower || strings.ReplaceAll(pm, " ", "") == compact {
			return p.Major
		}
	}
	return orig
}

func lowerASCII(s string) string {
	b := []byte(s)
	for i := 0; i < len(b); i++ {
		if b[i] >= 'A' && b[i] <= 'Z' {
			b[i] += 'a' - 'A'
		}
	}
	return string(b)
}

// MajorList 12 个专业名（onboarding 下拉 + Console 过滤）。
func MajorList() []string {
	out := make([]string, 0, len(MajorPresets))
	for _, p := range MajorPresets {
		out = append(out, p.Major)
	}
	return out
}
