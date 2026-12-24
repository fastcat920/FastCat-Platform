/// <reference types="vite/client" />

// Process documents locally. Only the edited plain text is sent on Save.
export async function extractText(file: File) {
  if (file.size > 8 * 1024 * 1024 || !file.size) throw Error('请选择 8 MB 以内的非空文件')
  const ext = file.name.split('.').pop()?.toLowerCase()
  const data = new Uint8Array(await file.arrayBuffer())
  let text = ''
  try {
    switch (ext) {
      case 'txt':
      case 'md':
      case 'markdown':
        text = new TextDecoder('utf-8', { fatal: true }).decode(data)
        break
      case 'pdf':
        text = await pdfText(data)
        break
      case 'docx':
        text = await wordText(data)
        break
      default:
        throw Error()
    }
  } catch {
    throw Error('无法提取正文，请检查文件格式。PDF 请使用不超过 100 页的未加密文本文件。')
  }
  text = text.trim()
  if (!text || text.includes('\0') || text.length > 200000)
    throw Error('正文为空或超过 20 万字，请检查后重新导入。扫描件需要先识别文字。')
  return text
}

async function pdfText(data: Uint8Array) {
  const [pdf, worker] = await Promise.all([
    import('pdfjs-dist'),
    import('pdfjs-dist/build/pdf.worker.min.mjs?url'),
  ])
  pdf.GlobalWorkerOptions.workerSrc = worker.default
  const task = pdf.getDocument({
    data,
    isEvalSupported: false,
    useWasm: false,
    disableFontFace: true,
    isOffscreenCanvasSupported: false,
  })
  task.onPassword = () => {
    void task.destroy()
  }
  try {
    const doc = await task.promise
    if (doc.numPages > 100) throw Error()
    let result = ''
    for (let index = 1; index <= doc.numPages; index++) {
      const page = await doc.getPage(index)
      const text = await page.getTextContent()
      for (const item of text.items)
        if ('str' in item) {
          result += item.str + (item.hasEOL ? '\n' : ' ')
          if (result.length > 200000) throw Error()
        }
      result += '\n'
      page.cleanup()
    }
    return result
  } finally {
    await task.destroy()
  }
}
async function wordText(data: Uint8Array) {
  const { Unzip, UnzipInflate } = await import('fflate')
  // Decompress only the main document, with a running output bound independent
  // of the ZIP header. Ignore relationships, attachments and external objects.
  const decoder = new TextDecoder('utf-8', { fatal: true })
  let raw = '',
    bytes = 0,
    seen = false,
    done = false
  const zip = new Unzip((entry) => {
    if (entry.name !== 'word/document.xml') return
    if (seen || (entry.originalSize ?? 0) > 8 * 1024 * 1024) throw Error()
    seen = true
    entry.ondata = (err, chunk, last) => {
      bytes += chunk.length
      if (err || bytes > 8 * 1024 * 1024) throw Error()
      raw += decoder.decode(chunk, { stream: !last })
      done = last
    }
    entry.start()
  })
  zip.register(UnzipInflate)
  for (let i = 0; i < data.length; i += 8192)
    zip.push(data.subarray(i, i + 8192), i + 8192 >= data.length)
  if (!done || /<!DOCTYPE|<!ENTITY/i.test(raw)) throw Error()
  const xml = new DOMParser().parseFromString(raw, 'application/xml')
  if (xml.querySelector('parsererror')) throw Error()
  return Array.from(xml.getElementsByTagNameNS('*', 'p'), (p) =>
    Array.from(p.getElementsByTagNameNS('*', 't'), (t) => t.textContent).join(''),
  ).join('\n')
}
