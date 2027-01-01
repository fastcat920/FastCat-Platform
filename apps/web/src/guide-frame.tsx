import MarkdownIt from 'markdown-it'
import { useMemo } from 'react'

const markdown = new MarkdownIt({ html: true, linkify: true })

// Keep author HTML out of the host DOM. Never grant same-origin, parent
// navigation, forms, clipboard reads, or a bridge into the account session.
const head = String.raw`<!doctype html><html lang="zh-CN"><head>
<meta charset="utf-8">
<meta http-equiv="Content-Security-Policy" content="default-src 'none'; img-src https: data:; style-src 'unsafe-inline'; script-src 'unsafe-inline'; frame-src https:; form-action 'none'; base-uri 'none'; connect-src 'none'">
<meta name="referrer" content="no-referrer">
<style>
:root{color-scheme:light dark}
body{margin:0;font:15px/1.7 system-ui,sans-serif;overflow-wrap:anywhere}
img,video,iframe,svg{max-width:100%}
img{height:auto;cursor:zoom-in}
pre,table{display:block;overflow:auto}
button,summary{cursor:pointer}
a{color:#447ae4}
dialog[data-zoom]{padding:0;border:none;background:transparent;max-width:96vw;max-height:95vh}
dialog[data-zoom]::backdrop{background:#000b}
dialog[data-zoom] img{display:block;max-height:94vh;cursor:zoom-out;object-fit:contain}
</style>
<script>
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
</script></head><body>`
export function GuideFrame({ body, html }: { body: string; html: string }) {
  const srcDoc = useMemo(() => head + (html || markdown.render(body)) + '</body></html>', [body, html])
  return (
    <iframe
      className="guideFrame"
      title="交互文档"
      loading="lazy"
      sandbox="allow-scripts allow-popups allow-downloads"
      referrerPolicy="no-referrer"
      allow="camera 'none'; microphone 'none'; geolocation 'none'; clipboard-read 'none'"
      key={srcDoc}
      src="/assets/guide-reader.html"
      onLoad={(event) => {
        const frame = event.currentTarget
        if (frame.dataset.delivered) return
        frame.dataset.delivered = 'true'
        frame.contentWindow?.postMessage(srcDoc, '*')
      }}
    />
  )
}
