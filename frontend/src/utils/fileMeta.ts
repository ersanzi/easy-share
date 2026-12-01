/**
 * 文件类型视觉分组与中文标签唯一真相源（供网盘列表、详情面板、回收站共用）。
 *
 * 纯展示分类，不参与预览或下载权限判断。
 */
export type FileKind = 'doc' | 'xls' | 'ppt' | 'pdf' | 'img' | 'zip' | 'audio' | 'video' | 'code' | 'generic'

const FILE_KIND_LABEL: Record<FileKind, string> = {
  doc: 'Word 文档',
  xls: 'Excel 表格',
  ppt: '演示文稿',
  pdf: 'PDF 文档',
  img: '图片',
  zip: '压缩包',
  audio: '音频',
  video: '视频',
  code: '文本 / 代码',
  generic: '文件',
}

export const fileKind = (name: string): FileKind => {
  const dot = name.lastIndexOf('.')
  const ext = dot > 0 ? name.slice(dot + 1).toLowerCase() : ''
  if (/^(docx?|rtf|odt|pages)$/.test(ext)) return 'doc'
  if (/^(xlsx?|csv|ods|numbers)$/.test(ext)) return 'xls'
  if (/^(pptx?|odp|key)$/.test(ext)) return 'ppt'
  if (ext === 'pdf') return 'pdf'
  if (/^(png|jpe?g|gif|webp|bmp|svg|ico|heic)$/.test(ext)) return 'img'
  if (/^(zip|rar|7z|tar|gz|bz2|xz)$/.test(ext)) return 'zip'
  if (/^(mp3|wav|flac|aac|m4a|ogg)$/.test(ext)) return 'audio'
  if (/^(mp4|mov|mkv|avi|webm|wmv)$/.test(ext)) return 'video'
  if (/^(md|txt|json|ya?ml|xml|html?|css|js|ts|jsx|tsx|go|py|java|sql|sh|log)$/.test(ext)) return 'code'
  return 'generic'
}

export const fileTypeLabel = (name: string, directory = false): string =>
  directory ? '文件夹' : FILE_KIND_LABEL[fileKind(name)]
