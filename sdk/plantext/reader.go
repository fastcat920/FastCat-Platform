package plantext

import (
	"html"
	"strings"
	"time"
)

// GuideRuns is the native fallback for devices without a browser.
func GuideRuns(source string) []Run {
	return parseHTML(cleanGuide(guideSource(source), true))
}

// GuidePage is a standalone local page. Author markup is always escaped into
// srcdoc with an opaque sandbox origin, never appended to the outer document.
func GuidePage(title, source string, browser bool) string {
	return GuidePageWithUpdate(title, source, browser, 0, false)
}

func GuidePageWithUpdate(title, source string, browser bool, updated int64, english bool) string {
	body := guideSource(source)
	permissions := ""
	script := ""
	if interactiveGuide.MatchString(body) {
		permissions = "allow-scripts"
		script = zoomScript
	} else {
		body = cleanGuide(body, false)
	}
	if browser {
		permissions += " allow-popups"
		script = "<base target=\"_blank\">" + script
	} else {
		script = strings.ReplaceAll(script, "a.target='_blank'", "a.target='_self'")
	}
	meta := ""
	if updated > 0 {
		label := "更新时间："
		if english {
			label = "Updated: "
		}
		meta = `<div class="fc-updated">` + label + time.Unix(updated, 0).Format("2006-01-02 15:04") + "</div>"
	}
	inner := readerHead + script + "<h1 class=\"fc-title\">" + html.EscapeString(title) + "</h1>" + meta + body
	return `<!doctype html><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><meta name="referrer" content="no-referrer"><title>` + html.EscapeString(title) + `</title><style>:root{color-scheme:light dark}body{margin:0}iframe{display:block;width:100%;height:100vh;height:100dvh;border:0}</style><iframe sandbox="` + strings.TrimSpace(permissions) + `" referrerpolicy="no-referrer" allow="camera 'none'; microphone 'none'; geolocation 'none'; clipboard-read 'none'" srcdoc="` + html.EscapeString(inner) + `"></iframe>`
}

const readerHead = `<!doctype html><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<meta http-equiv="Content-Security-Policy" content="default-src 'none'; img-src https: data:; style-src 'unsafe-inline'; script-src 'unsafe-inline'; frame-src https:; form-action 'none'; base-uri 'none'; connect-src 'none'; object-src 'none'">
<meta name="referrer" content="no-referrer">
<style>
:root{color-scheme:light dark;--accent:#4566ae;--line:#e1e5ed;--soft:#f3f5fa}
@media(prefers-color-scheme:dark){:root{--accent:#a6bfff;--line:#32343a;--soft:#1d2027}}
body{font:16px/1.72 system-ui,sans-serif;overflow-wrap:anywhere;max-width:44em;margin:auto;padding:20px 20px 48px}
.fc-title{font-size:22px;font-weight:600;margin:0 0 8px}.fc-updated{font-size:13px;opacity:.72;margin:0 0 16px;padding-bottom:14px;border-bottom:1px solid var(--line)}
h1,h2,h3,h4,h5,h6{line-height:1.35}h1{font-size:1.45em}h2{font-size:1.3em}h3{font-size:1.15em}
p{margin:.7em 0}ol,ul{padding-left:1.45em}li{margin:.32em 0}
a{color:var(--accent)}blockquote{margin:1em 0;border-left:3px solid var(--accent);padding:.3em 1em;background:var(--soft)}
pre,table{max-width:100%;overflow:auto;display:block}pre{background:var(--soft);padding:.8em;border-radius:12px}
code{font:.9em ui-monospace,monospace;background:var(--soft)}table{border-collapse:collapse}
th,td{padding:.45em .7em;border:1px solid var(--line)}th{background:var(--soft)}
.step-header{display:flex;align-items:center;gap:10px;font-weight:650;padding-bottom:9px;border-bottom:1px solid var(--line);margin:1.6em 0 .8em}
.step-number{display:grid;place-items:center;min-width:2em;height:2em;border-radius:50%;background:#4566ae;color:white}
.official-link,.align-center{text-align:center}.align-right{text-align:right}
.official-btn{display:inline-block;background:#4566ae;color:white;padding:7px 22px;border-radius:30px;text-decoration:none;font-weight:600}
img,video,iframe,svg{max-width:100%}img{height:auto;cursor:zoom-in}
button,summary{cursor:pointer}
dialog[data-zoom]{padding:0;border:none;background:transparent;max-width:96vw;max-height:95vh}
dialog[data-zoom]::backdrop{background:#000b}
dialog[data-zoom] img{display:block;max-height:94vh;cursor:zoom-out;object-fit:contain}
.ink-red{color:#cb3434}.ink-orange{color:#c25109}.ink-gold{color:#916900}.ink-green{color:#16813e}.ink-teal{color:#087b70}.ink-cyan{color:#007998}.ink-blue{color:#1763df}.ink-indigo{color:#4847ca}.ink-purple{color:#8a35c8}.ink-pink{color:#c33178}.ink-brown{color:#925137}.ink-gray{color:#667085}
      @media(prefers-color-scheme:dark){.ink-red{color:#ff8585}.ink-orange{color:#ffab6d}.ink-gold{color:#f5cf58}.ink-green{color:#61d684}.ink-teal{color:#55d6bf}.ink-cyan{color:#5dd5ed}.ink-blue{color:#81b6ff}.ink-indigo{color:#a4a5ff}.ink-purple{color:#cd9aff}.ink-pink{color:#ff93cb}.ink-brown{color:#e3aa8f}.ink-gray{color:#acb6c8}}
</style>`

const zoomScript = `<script>
document.addEventListener('click',function(e){
 const a=e.target.closest('a[href]')
 if(a){
 const href=a.getAttribute('href')
 if(/^https?:\/\//i.test(href)){a.target='_blank';a.rel='noopener noreferrer'}
 else if(!href.startsWith('#'))e.preventDefault()
 return
 }
 if(e.defaultPrevented||e.target.closest('button,[onclick],label,dialog')||e.target.tagName!=='IMG')return
 const d=document.createElement('dialog')
 if(!d.showModal)return
 d.dataset.zoom=''
 const image=new Image()
 image.src=e.target.currentSrc
 image.alt=e.target.alt
 d.append(image)
 document.body.append(d)
 d.onclick=()=>d.close()
 d.onclose=()=>d.remove()
 d.showModal()
})
</script>`
