;
// 1.35.0 — Folheto da Educação em Word EDITÁVEL (texto e tabelas, não imagens), ao estilo do folheto do INE:
// A4 horizontal, duas páginas com três painéis cada (tríptico). Página 1: por dentro da dobra (apresentação e território),
// verso (instituição, ficha e nota técnica) e capa. Página 2: a educação em números, rede escolar e eficácia, condições
// e glossário. Cada painel é uma célula de altura fixa; o conteúdo distribui-se pelos painéis para encher a página
// (de baixo para cima: o que sobra de um painel passa para o seguinte) e as tabelas têm cabeçalho na cor do tema,
// linhas alternadas e números alinhados à direita.
'use strict';
function construir(D, doc, emblema) {
  const hx = (v, d) => (/^#?[0-9A-Fa-f]{6}$/.test(String(v || '')) ? String(v).replace('#', '').toUpperCase() : d);
  const BR = hx(doc.tema?.br, '0A6B45'), AC = hx(doc.tema?.ac, 'B07C00'), TX = hx(doc.tema?.txt, '13221B'), MU = '4A5A52', FONT = 'Arial';
  const tinta = (hex, f) => { const n = parseInt(hex, 16); return [(n >> 16) & 255, (n >> 8) & 255, n & 255].map((x) => Math.round(x + (255 - x) * f).toString(16).padStart(2, '0')).join('').toUpperCase(); };
  const CL = tinta(BR, 0.88), CL2 = tinta(BR, 0.95);
  const run = (t, o = {}) => new D.TextRun({ text: String(t ?? ''), font: FONT, size: o.size || 17, bold: o.bold, italics: o.italics, color: o.color || TX, allCaps: o.caps });
  const P = (t, o = {}) => new D.Paragraph({ alignment: o.al ?? D.AlignmentType.JUSTIFIED, spacing: { before: o.antes || 0, after: o.depois ?? 80, line: o.line || 252 }, keepNext: o.keep, border: o.borda, children: Array.isArray(t) ? t : [run(t, o)] });
  const sem = { style: D.BorderStyle.NONE, size: 0, color: 'FFFFFF' }; const semB = { top: sem, bottom: sem, left: sem, right: sem, insideHorizontal: sem, insideVertical: sem };
  const fino = { style: D.BorderStyle.SINGLE, size: 2, color: tinta(BR, 0.7) };
  const PAG_W = 16838, PAG_H = 11906, MG = 420; const COL = Math.floor((PAG_W - 2 * MG) / 3); const ALT = PAG_H - 2 * MG - 40;
  const titulo = (t, antes = 140) => P([run(String(t).toUpperCase(), { size: 19, bold: true, color: BR })], { al: D.AlignmentType.LEFT, antes, depois: 90, keep: true, borda: { bottom: { style: D.BorderStyle.SINGLE, size: 10, color: AC, space: 2 } } });
  // tabelas largas num painel estreito: troca linhas e colunas (indicadores nas linhas, níveis nas colunas), como no folheto do INE
  const transpor = (b) => (b.cab.length > 5 && b.linhas.length <= 5 && !b.linhas.some((l) => l.sec) ? { ...b, cab: [b.cab[0] === 'Nível' ? 'Indicador' : '', ...b.linhas.map((l) => String(l[0]).replace(/^Ensino Primário$/, 'EP').replace(/^ES 1º ciclo$/i, 'ESG1').replace(/^ES 2º ciclo$/i, 'ESG2'))], linhas: b.cab.slice(1).map((c, i) => [c, ...b.linhas.map((l) => l[i + 1])]) } : b);
  const tabela = (b0) => { const b = transpor(b0);
    const nc = b.cab.length; const sz = nc > 6 ? 13 : nc > 4 ? 14 : 16;
    const cel = (t, o = {}) => new D.TableCell({ shading: o.fill ? { type: D.ShadingType.CLEAR, color: 'auto', fill: o.fill } : undefined, margins: { top: 30, bottom: 30, left: 50, right: 50 }, verticalAlign: D.VerticalAlign.CENTER,
      borders: { top: fino, bottom: fino, left: sem, right: sem }, children: [new D.Paragraph({ alignment: o.al, spacing: { after: 0, line: 230 }, children: [run(t, { size: sz, bold: o.bold, color: o.cor })] })] });
    const rows = [new D.TableRow({ tableHeader: true, cantSplit: true, children: b.cab.map((c, i) => cel(c, { bold: true, cor: 'FFFFFF', fill: BR, al: i ? D.AlignmentType.CENTER : D.AlignmentType.LEFT })) })];
    b.linhas.forEach((l, j) => { if (l.sec) return; const tot = /^(Total|Província)/.test(String(l[0])) && !b.cab.includes('Total'); rows.push(new D.TableRow({ cantSplit: true, children: l.map((c, i) => cel(c, { bold: tot, fill: tot ? CL : j % 2 ? CL2 : undefined, al: i ? D.AlignmentType.RIGHT : D.AlignmentType.LEFT })) })); });
    const out = [P([run(String(b.titulo || '').replace(/^Tabela \d+:\s*/, ''), { size: 15, bold: true, color: BR })], { al: D.AlignmentType.LEFT, depois: 40, keep: true }), new D.Table({ width: { size: 100, type: D.WidthType.PERCENTAGE }, rows, borders: { top: fino, bottom: fino, left: sem, right: sem, insideHorizontal: fino, insideVertical: sem } })];
    if (b.fonte) out.push(P([run('Fonte: ' + b.fonte, { size: 12, italics: true, color: MU })], { al: D.AlignmentType.LEFT, antes: 30, depois: 90 })); else out.push(P('', { depois: 60 }));
    return out;
  };
  // os principais números numa grelha de cartões (2 por linha), todos os que foram escolhidos
  const kpis = (itens) => { const rows = []; for (let i = 0; i < itens.length; i += 2) { const par = itens.slice(i, i + 2); while (par.length < 2) par.push(null);
      rows.push(new D.TableRow({ cantSplit: true, children: par.map((x) => new D.TableCell({ width: { size: 50, type: D.WidthType.PERCENTAGE }, shading: x ? { type: D.ShadingType.CLEAR, color: 'auto', fill: CL2 } : undefined, margins: { top: 50, bottom: 50, left: 80, right: 60 },
        borders: { top: sem, bottom: sem, right: sem, left: x ? { style: D.BorderStyle.SINGLE, size: 18, color: AC } : sem }, children: x ? [new D.Paragraph({ spacing: { after: 0 }, children: [run(x[1], { size: 30, bold: true, color: BR })] }), new D.Paragraph({ spacing: { after: 0 }, children: [run(x[0], { size: 14, color: MU })] })] : [new D.Paragraph('')] })) })); }
    return [new D.Table({ width: { size: 100, type: D.WidthType.PERCENTAGE }, rows, borders: { ...semB, insideHorizontal: { style: D.BorderStyle.SINGLE, size: 24, color: 'FFFFFF' }, insideVertical: { style: D.BorderStyle.SINGLE, size: 24, color: 'FFFFFF' } } }), P('', { depois: 60 })];
  };
  const imagem = (b) => { const w = Math.round((COL / 1440) * 96) - 24; const hh = Math.round((b.h * w) / b.w);
    return [P([run(String(b.titulo || '').replace(/^Gráfico \d+:\s*/, ''), { size: 15, bold: true, color: BR })], { al: D.AlignmentType.LEFT, depois: 40, keep: true }), new D.Paragraph({ alignment: D.AlignmentType.CENTER, spacing: { after: 40 }, children: [new D.ImageRun({ type: 'png', data: Buffer.from(b.png, 'base64'), transformation: { width: w, height: hh } })] }), ...(b.fonte ? [P([run('Fonte: ' + b.fonte, { size: 12, italics: true, color: MU })], { al: D.AlignmentType.LEFT, depois: 90 })] : [])]; };
  // blocos → elementos com um peso aproximado (altura), para repartir pelos painéis
  const secs = []; let cur = null;
  for (const b of doc.blocos || []) {
    if (b.t === 'h1') { cur = { tit: b.texto, els: [], peso: 2 }; secs.push(cur); continue; }
    if (!cur) { cur = { tit: '', els: [], peso: 0 }; secs.push(cur); }
    if (b.t === 'p' && b.termo) { cur.els.push(P([run(b.termo + ': ', { bold: true, color: BR }), run(b.texto)], { depois: 70 })); cur.peso += 1 + String(b.texto).length / 60; }
    else if (b.t === 'p') { cur.els.push(P(b.texto)); cur.peso += 1 + String(b.texto).length / 60; }
    else if (b.t === 'kpis') { cur.els.push(...kpis(b.itens)); cur.peso += Math.ceil(b.itens.length / 2) * 3; }
    else if (b.t === 'tabela') { const tb = transpor(b); cur.els.push(...tabela(b)); cur.peso += 3 + tb.linhas.length * 1.5; }
    else if (b.t === 'img' && b.png) { cur.els.push(...imagem(b)); cur.peso += 3 + ((b.h / b.w) * 22); }
  }
  // painéis interiores (página 2) e o painel de apresentação (página 1): reparte as secções pela ordem, para encher
  const apres = secs.filter((s) => /Apresenta|Território/i.test(s.tit)); const nums = secs.find((s) => /em números/i.test(s.tit)); if (nums && apres.reduce((t, s) => t + s.peso, 0) + Math.min(nums.peso, 18) < 40) { const kp = nums.els.slice(0, 2); nums.els = nums.els.slice(2); nums.peso = Math.max(2, nums.peso - 14); apres.push({ tit: 'A Educação em Números', els: kp, peso: 14 }); nums.tit = 'Rede Escolar, Alunos e Professores'; } const resto = secs.filter((s) => !apres.includes(s) && !/Glossário/i.test(s.tit)); const glos = secs.filter((s) => /Glossário/i.test(s.tit));
  const total = resto.reduce((t, s) => t + s.peso, 0) + glos.reduce((t, s) => t + s.peso, 0); const alvo = total / 3; const grupos = [[], [], []]; let k = 0, acc = 0;
  for (const s of [...resto, ...glos]) { if (k < 2 && acc + s.peso / 2 > alvo * (k + 1)) k++; grupos[k].push(s); acc += s.peso; }
  // encher o painel: o espaço que sobra reparte-se entre as secções (antes de cada título), até ao fundo da página
  const CAP = 40; const LINHA = 255;
  const montar = (ss) => { const w = ss.reduce((t, s) => t + s.peso, 0); const folga = Math.max(0, CAP - w) * LINHA; const gap = ss.length > 1 ? Math.min(900, folga / ss.length) : Math.min(600, folga / 2);
    return ss.flatMap((s, i) => [...(s.tit ? [titulo(s.tit, i === 0 ? 0 : 140 + gap)] : []), ...s.els]); };
  const pain = grupos.map(montar);
  // verso: instituição, ficha e nota técnica
  const cc = doc.contracapa || {}; const verso = [];
  if (emblema) verso.push(new D.Paragraph({ alignment: D.AlignmentType.CENTER, spacing: { before: 600, after: 120 }, children: [new D.ImageRun({ type: 'png', data: emblema, transformation: { width: 56, height: 57 } })] }));
  for (const [i, l] of [cc.republica || 'República de Moçambique', ...(cc.linhas || [])].entries()) verso.push(P([run(l, { size: i < 3 ? 18 : 15, bold: i < 3, color: i < 3 ? BR : MU })], { al: D.AlignmentType.CENTER, depois: 30 }));
  const kv = (linhas) => new D.Table({ width: { size: 100, type: D.WidthType.PERCENTAGE }, borders: { top: fino, bottom: fino, left: sem, right: sem, insideHorizontal: fino, insideVertical: sem },
    rows: linhas.map(([a, b]) => new D.TableRow({ cantSplit: true, children: [new D.TableCell({ width: { size: 36, type: D.WidthType.PERCENTAGE }, shading: { type: D.ShadingType.CLEAR, color: 'auto', fill: CL2 }, margins: { top: 30, bottom: 30, left: 60, right: 60 }, children: [new D.Paragraph({ alignment: D.AlignmentType.RIGHT, spacing: { after: 0 }, children: [run(a, { size: 13, bold: true, color: BR })] })] }),
      new D.TableCell({ margins: { top: 30, bottom: 30, left: 80, right: 40 }, children: String(b ?? '').split('\n').map((x) => new D.Paragraph({ spacing: { after: 0 }, children: [run(x, { size: 13 })] })) })] })) });
  const ft = (doc.fichaTecnica || []).filter(([a]) => !/^__/.test(a)).slice(0, 8); if (ft.length) verso.push(P([run('Ficha Técnica', { size: 18, bold: true, color: BR })], { al: D.AlignmentType.CENTER, antes: 280, depois: 60 }), kv(ft));
  if (doc.notaTecnica?.length) verso.push(P([run('Nota Técnica', { size: 18, bold: true, color: BR })], { al: D.AlignmentType.CENTER, antes: 200, depois: 60 }), kv(doc.notaTecnica));
  // capa
  const capa = [];
  if (emblema) capa.push(new D.Paragraph({ alignment: D.AlignmentType.CENTER, spacing: { before: 300, after: 120 }, children: [new D.ImageRun({ type: 'png', data: emblema, transformation: { width: 70, height: 71 } })] }));
  capa.push(P([run('República de Moçambique', { size: 18, bold: true })], { al: D.AlignmentType.CENTER, depois: 30 }));
  for (const e of doc.entidade || []) capa.push(P([run(e, { size: 17, bold: true, color: MU })], { al: D.AlignmentType.CENTER, depois: 20 }));
  capa.push(P([run(doc.titulo || 'Folheto da Educação', { size: 48, bold: true, color: BR })], { al: D.AlignmentType.CENTER, antes: 1400, depois: 160 }));
  capa.push(P([run(doc.subtitulo || '', { size: 24, color: TX })], { al: D.AlignmentType.CENTER, depois: 160, borda: { bottom: { style: D.BorderStyle.SINGLE, size: 12, color: AC, space: 6 } } }));
  if (doc.capaArte?.mapa?.png) { const w = Math.round((COL / 1440) * 96) - 80; const hh = Math.round((doc.capaArte.mapa.h * w) / doc.capaArte.mapa.w); capa.push(new D.Paragraph({ alignment: D.AlignmentType.CENTER, spacing: { before: 200, after: 120 }, children: [new D.ImageRun({ type: 'png', data: Buffer.from(doc.capaArte.mapa.png, 'base64'), transformation: { width: w, height: Math.min(hh, 260) } })] })); }
  capa.push(P([run(doc.dataLocal || '', { size: 18, bold: true })], { al: D.AlignmentType.CENTER, antes: 300 }));
  // painel = célula de altura fixa; o painel do meio da página 1 é o verso, o da direita a capa (como no folheto dobrado)
  const painel = (els, o = {}) => new D.TableCell({ width: { size: COL, type: D.WidthType.DXA }, verticalAlign: o.va || D.VerticalAlign.TOP, shading: o.fill ? { type: D.ShadingType.CLEAR, color: 'auto', fill: o.fill } : undefined,
    margins: { top: 160, bottom: 120, left: 240, right: 240 }, borders: { top: sem, bottom: sem, left: sem, right: o.dobra ? { style: D.BorderStyle.DOTTED, size: 4, color: 'B8C4BD' } : sem }, children: els.length ? els : [new D.Paragraph('')] });
  const pagina = (cs) => new D.Table({ width: { size: COL * 3, type: D.WidthType.DXA }, columnWidths: [COL, COL, COL], layout: D.TableLayoutType.FIXED, borders: semB, rows: [new D.TableRow({ height: { value: ALT, rule: D.HeightRule.ATLEAST }, cantSplit: true, children: cs })] });
  const ap = montar(apres);
  const pg1 = pagina([painel(ap, { dobra: true }), painel(verso, { dobra: true, va: D.VerticalAlign.BOTTOM }), painel(capa, { fill: CL2 })]);
  const pg2 = pagina([painel(pain[0], { dobra: true }), painel(pain[1], { dobra: true }), painel(pain[2])]);
  const vz = () => new D.Header({ children: [new D.Paragraph({ children: [] })] }); const vzF = () => new D.Footer({ children: [new D.Paragraph({ children: [] })] });
  const pg = { orientation: D.PageOrientation.LANDSCAPE, size: { width: PAG_W, height: PAG_H }, margin: { top: MG, bottom: MG, left: MG, right: MG, header: 0, footer: 0 } };
  return new D.Document({ creator: 'Alberto Adélia Manhice', lastModifiedBy: 'Alberto Adélia Manhice', title: doc.titulo, subject: doc.assunto || doc.subtitulo || '', keywords: doc.palavras || 'educação; estatística; Tete; folheto', description: doc.subtitulo || 'Folheto da Educação',
    styles: { default: { document: { run: { font: FONT, size: 17 } } } },
    sections: [{ properties: { page: pg }, headers: { default: vz() }, footers: { default: vzF() }, children: [pg1] }, { properties: { type: D.SectionType.NEXT_PAGE, page: pg }, headers: { default: vz() }, footers: { default: vzF() }, children: [pg2] }] });
}
module.exports = { construir }