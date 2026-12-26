// VitePress compiles the HTML of a page as a Vue template, and copies parts of
// the Markdown into it unescaped. A page could therefore run code during the
// build and in the browser. These checks fail the build instead.

// Front matter can hold JavaScript, and an included file its own front matter.
export function checkSource(page, source) {
  if (/^\uFEFF?---/.test(source)) throw new Error(`docs/${page} starts with front matter or a rule, which the site does not allow`)
  if (/@include|__VP_/.test(source)) throw new Error(`docs/${page} contains @include or __VP_, which the site does not allow`)
}

const tags = 'a|blockquote|br|button|code|del|details|div|em|h[1-6]|hr|img|input|label|li|ol|p|pre|s|span|strong|summary|table|tbody|td|th|thead|tr|ul'
const attributes = 'alt|aria-label|checked|class|data-title|disabled|for|height|href|id|name|rel|src|start|style|tabindex|target|title|type|v-pre|width'
const tag = new RegExp(`</?(?:${tags})(?: (?:${attributes})(?:="[^"<>]*")?)* ?/?>`, 'y')

// Every `<` has to start a tag with nothing but these static attributes. `{{`
// would start an expression, and Vite runs an image whose URL has a query.
export function checkRendered(page, html) {
  for (let i = html.indexOf('<'); i !== -1; i = html.indexOf('<', tag.lastIndex)) {
    tag.lastIndex = i
    if (!tag.test(html)) throw new Error(`docs/${page} becomes HTML that the site does not allow: ${html.slice(i, i + 120)}`)
    const image = html.slice(i, tag.lastIndex).match(/^<img .*?src="([^"]*)"/)
    if (image && !/^[\w./-]+\.(?:png|svg)$/.test(image[1])) throw new Error(`docs/${page} has an image that the site does not allow: ${image[1]}`)
  }
  return html.replaceAll('{{', '&#123;&#123;')
}
