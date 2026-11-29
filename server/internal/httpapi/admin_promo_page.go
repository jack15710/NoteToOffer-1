// admin_promo_page.go — r127 推广审核页（极简：待审列表 + 截图 + 通过/拒绝）。
package httpapi

import (
	"encoding/json"
	"time"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

func (s *Server) handleAdminPromoPage(w http.ResponseWriter, r *http.Request) {
	s.ensurePromoTables()
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	if status == "" {
		status = "pending"
	}
	rows, err := s.Store.DB.Query(`SELECT id,account_id,platform,images,ocr_text,note,status,created_at
		FROM promo_claims WHERE status=? ORDER BY created_at ASC LIMIT 100`, status)
	type row struct{ ID, Acct, Platform, Images, OCR, Note, Status, At string }
	list := []row{}
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var x row
			if rows.Scan(&x.ID, &x.Acct, &x.Platform, &x.Images, &x.OCR, &x.Note, &x.Status, &x.At) == nil {
				list = append(list, x)
			}
		}
	}
	var b strings.Builder
	b.WriteString(`<!doctype html><html lang="zh"><meta charset="utf-8"><title>推广审核</title>
<style>body{font:14px -apple-system,Helvetica,sans-serif;margin:24px;color:#222}
.card{border:1px solid #ddd;border-radius:8px;padding:12px;margin:12px 0}
.thumb{height:120px;margin:4px;border:1px solid #eee}
.ocr{background:#f7f7f7;padding:8px;white-space:pre-wrap;max-height:120px;overflow:auto}
button{padding:6px 12px;margin-right:8px}input{width:60px}</style>
<h2>推广审核 · ` + status + `</h2><div id=msg></div>`)
	for _, x := range list {
		imgs := []string{}
		_ = json.Unmarshal([]byte(x.Images), &imgs)
		b.WriteString(`<div class=card><div><b>` + x.ID + `</b> · ` + x.Platform + ` · ` + x.At + ` · ` + x.Acct + `</div>`)
		for i := range imgs {
			b.WriteString(fmt.Sprintf(`<a href="/admin/promo/claims/%s/image/%d" target=_blank><img class=thumb src="/admin/promo/claims/%s/image/%d"></a>`, x.ID, i, x.ID, i))
		}
		if strings.TrimSpace(x.OCR) != "" {
			b.WriteString(`<div class=ocr>` + htmlEscape(x.OCR) + `</div>`)
		}
		if strings.TrimSpace(x.Note) != "" {
			b.WriteString(`<div>备注：` + htmlEscape(x.Note) + `</div>`)
		}
		b.WriteString(fmt.Sprintf(`<div>对齐<input id=a_%s type=number value=5> 方向<input id=d_%s type=number value=5> 教练<input id=c_%s type=number value=10>
			<button onclick="review('%s',true)">通过</button><button onclick="review('%s',false)">拒绝</button></div></div>`, x.ID, x.ID, x.ID, x.ID, x.ID))
	}
	b.WriteString(`<script>
async function review(id,ok){const v=()=>parseInt(document.getElementById('a_'+id).value||'0');
const d=()=>parseInt(document.getElementById('d_'+id).value||'0');
const c=()=>parseInt(document.getElementById('c_'+id).value||'0');
const r=await fetch('/api/admin/promo/claims/'+id+'/review',{method:'POST',headers:{'Content-Type':'application/json'},
body:JSON.stringify({approve:ok,align:v(),direction:d(),coach:c()})});
document.getElementById('msg').textContent=r.ok?'已处理 '+id:('失败 '+r.status);
if(r.ok)setTimeout(()=>location.reload(),400);}
</script></html>`)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte(b.String()))
}

func (s *Server) handleAdminPromoImage(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	idx := r.PathValue("n")
	var images string
	if err := s.Store.DB.QueryRow(`SELECT images FROM promo_claims WHERE id=?`, id).Scan(&images); err != nil {
		http.NotFound(w, r)
		return
	}
	list := []string{}
	_ = json.Unmarshal([]byte(images), &list)
	n := 0
	fmt.Sscanf(idx, "%d", &n)
	if n < 0 || n >= len(list) {
		http.NotFound(w, r)
		return
	}
	p := filepath.Clean(list[n])
	if !strings.HasPrefix(p, filepath.Clean(filepath.Join("data", "promo-claims"))) {
		http.NotFound(w, r)
		return
	}
	f, err := os.Open(p)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	http.ServeContent(w, r, filepath.Base(p), time.Time{}, f)
}

func htmlEscape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
}
