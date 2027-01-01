export function CopyLanguage({
  english,
  select,
  preview = false,
}: {
  english: boolean
  select: (value: boolean) => void
  preview?: boolean
}) {
  return (
    <div className="copyLanguage">
      <div className="annKinds" role="group" aria-label={preview ? '预览语言' : '编辑语言'}>
        <button type="button" aria-pressed={!english} onClick={() => select(false)}>
          中文
        </button>
        <button type="button" aria-pressed={english} onClick={() => select(true)}>
          English
        </button>
      </div>
      {english && <small>{preview ? '未翻译的字段显示中文' : '英文为选填，留空的字段将显示中文'}</small>}
    </div>
  )
}
