// 当前 Vue 编译器尚未收录 search；明确保留原生标签，避免同名函数被当作组件执行。
export const nativeHtmlCompilerOptions = {
  isCustomElement: (tag: string) => tag === 'search',
}
