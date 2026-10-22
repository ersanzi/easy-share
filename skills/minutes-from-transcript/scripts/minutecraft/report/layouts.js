/* 布局组件只重排现有字段；所有正文与富文本转义仍由 report.html 提供。 */
window.MinuteLayouts = {
  topicTable(topic, index, {esc, rich, minuteRange, ledger = false}) {
    const rows = [];
    const groupContent = (paragraphs, title = '', status = '') => {
      const badge = status ? `<span class="status-badge" data-status="${esc(status)}">${esc(status)}</span>` : '';
      return `<div class="record-group">${title ? `<h3 class="record-group-title">${esc(title)}</h3>` : ''}${badge}${paragraphs.map(value => `<p class="record-text">${rich(value)}</p>`).join('')}</div>`;
    };
    const row = (label, paragraphs, title = '', status = '', analysis = false) => {
      if (!paragraphs.length) return;
      rows.push(`<tr${analysis ? ' class="record-analysis"' : ''}><th scope="row">${esc(label)}</th><td>${groupContent(paragraphs, title, status)}</td></tr>`);
    };
    if (topic.summary) row('议题概述', [topic.summary]);
    if (topic.focus?.length) row('讨论聚焦', topic.focus);
    for (const section of topic.sections || []) {
      const groups = [];
      for (const group of section.groups?.length ? section.groups : section.items || []) {
        const paragraphs = [...(group.items?.length ? group.items : group.bullets || [])];
        if (group.note) paragraphs.push(group.note);
        if (paragraphs.length) groups.push(groupContent(paragraphs, group.title || '', group.tag || ''));
      }
      if (groups.length) rows.push(`<tr class="record-section-row"><th scope="row">${esc(section.title)}</th><td>${groups.join('')}</td></tr>`);
    }
    if (!ledger) for (const decision of topic.decisions || []) {
      row(decision.kind === 'action' ? '行动安排' : '会议决策', decision.items || [], decision.title || '');
    }
    if (topic.insights?.length) row('AI 分析 · 供参考', topic.insights, '', '', true);
    const columns = 2;
    const time = minuteRange(topic.start, topic.end);
    return `<section class="topic record-topic-section" data-topic="${index + 1}"><table class="record-topic-table${ledger ? ' log-table' : ''}">
      <colgroup>${ledger ? '<col style="width:18%"><col style="width:82%">' : '<col style="width:22%"><col style="width:78%">'}</colgroup>
      <thead><tr><th colspan="${columns}"><span class="record-topic-no">${String(index + 1).padStart(2,'0')}</span>${esc(topic.title)}${time ? `<span class="record-topic-time">${time}</span>` : ''}</th></tr></thead>
      <tbody>${rows.join('')}</tbody></table></section>`;
  },

  hero(data, {esc, metaRows, participants, total, action = false}) {
    const details = [...metaRows, ...(total ? [['会议时长', `${Math.round(total / 60)} 分钟`]] : [])];
    return `<header class="hero ${action ? 'ledger-hero' : 'editorial-hero'}"><div class="document-kicker"><span>${action ? '行动跟进台账' : '会议简报'}</span><span>${esc(data.category || '会议纪要')}</span></div>
      <div class="document-heading"><div class="document-title"><h1>${esc(data.title || '会议纪要')}</h1>${data.subtitle ? `<p class="hero-sub">${esc(data.subtitle)}</p>` : ''}</div>
      ${details.length || participants.length ? `<div class="document-details"><dl>${details.map(([label,value]) => `<div><dt>${esc(label)}</dt><dd>${esc(value)}</dd></div>`).join('')}</dl>${participants.length ? `<p class="document-people">参与人<br>${participants.map(esc).join('、')}</p>` : ''}</div>` : ''}</div></header>`;
  },

  brief(points, decisions, {esc, rich, note, actions = 0}) {
    if (!points.length && !decisions.length) return '';
    const split = points.length && (decisions.length || actions);
    return `<section class="brief editorial-brief" data-module="brief"><p class="brief-label">管理速览 · 原文选摘</p><h2>会议结果速览</h2>
      <table class="brief-columns" role="presentation"><colgroup>${split ? '<col style="width:63%"><col style="width:37%">' : '<col style="width:100%">'}</colgroup><tbody><tr>${points.length ? `<td class="brief-main${split ? '' : ' brief-only'}">
      ${points.map((point,index) => `<div class="brief-lead"><span class="brief-number">${String(index + 1).padStart(2,'0')}</span><p>${rich(point)}</p></div>`).join('')}
      </td>` : ''}${decisions.length || actions ? `<td class="brief-side${split ? '' : ' brief-only'}">${decisions.length ? `<h3>明确决策 · 选摘</h3>${decisions.map(point => `<p>${esc(point)}</p>`).join('')}` : ''}
      ${actions ? `<div class="brief-count"><strong>${actions}</strong><span>项后续行动<br>详见完整纪要</span></div>` : ''}</td>` : ''}</tr></tbody></table>
      <p class="brief-note">${esc(note)}</p></section>`;
  },

  decisions(decisions, {esc}) {
    if (!decisions.length) return '';
    return `<section class="decision-index ledger-decisions" data-module="decisions"><h2>全部决策与行动安排</h2><table class="decision-ledger"><colgroup><col style="width:28%"><col style="width:12%"><col style="width:60%"></colgroup><thead><tr><th>来源议题</th><th>类别</th><th>会议原文</th></tr></thead><tbody>
      ${decisions.map(decision => `<tr><td>${esc(decision.topic)}${decision.title ? `<small> / ${esc(decision.title)}</small>` : ''}</td><td>${decision.kind === 'action' ? '行动安排' : '会议决策'}</td><td>${(decision.items || []).map(point => `<p>${esc(point)}</p>`).join('')}</td></tr>`).join('')}
      </tbody></table></section>`;
  },
};
