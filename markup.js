}
// @ts-check
// EduData Concept — limpeza do HTML/SVG antes de o imprimir em PDF (Fase 6: extraído do main.js)
// Retira scripts, iframes, objectos, atributos de eventos, endereços externos e foreignObject. Os estilos do documento
// ficam (sem eles o PDF sai sem formatação); dentro dos SVG os estilos saem, e em todos saem @import e url() externos.

/**
 * @param {string} html
 * @returns {string}
 */
function sanitizarMarkup(html) {
  let s = String(html || '');
  s = s
    .replace(/<script[\s\S]*?<\/script>/gi, '')
    .replace(/<iframe[\s\S]*?<\/iframe>/gi, '')
    .replace(/<object[\s\S]*?<\/object>/gi, '');
  s = s.replace(/\s+on[a-z]+\s*=\s*(['"]).*?\1/gi, '').replace(/\s+(?:href|src)\s*=\s*(['"])(?!data:image\/(?:png|jpeg|gif|svg\+xml);|app:|#).*?\1/gi, '');
  s = s.replace(/<foreignObject[\s\S]*?<\/foreignObject>/gi, '');
  // 1.30.0: os estilos do documento (no <head>) ficam — sem eles o PDF saía sem formatação; tiram-se só os que vêm dentro
  // de gráficos SVG e, em todos, as importações e os endereços externos
  s = s.replace(/<svg\b[\s\S]*?<\/svg>/gi, (svg) => svg.replace(/<style[\s\S]*?<\/style>/gi, ''));
  s = s.replace(/<style([^>]*)>([\s\S]*?)<\/style>/gi, (_, at, css) => `<style${at}>${css.replace(/@import[^;]*;?/gi, '').replace(/url\(\s*(['"]?)(?!data:|#)[^)]*\)/gi, 'none')}</style>`);
  return s;
}
module.exports = { sanitizarMarkup }