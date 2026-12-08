// ==UserScript==
// @name         nzb-scout for abook.link
// @namespace    nzb-scout
// @version      1.0.3
// @description  Start a search in your nzb-scout server from an unlocked release.
// @match        https://abook.link/*
// @run-at       document-idle
// @grant        none
// @updateURL    __NZB_SCOUT_SCRIPT_URL__
// @downloadURL  __NZB_SCOUT_SCRIPT_URL__
// ==/UserScript==

(() => {
  'use strict';

  const scoutOrigin = "__NZB_SCOUT_ORIGIN__";
  const logoURL = "__NZB_SCOUT_LOGO__";
  const rowSelector = '[data-nzb-scout-search]';
  const style = document.createElement('style');
  style.textContent = `
    .abook-gate-lbl:has(> [data-nzb-scout-search]) {
      display: flex;
      align-items: center;
      flex-wrap: wrap;
      gap: .5rem .75rem;
    }
    [data-nzb-scout-search] { margin-block: .5em; max-width: 100%; }
    .abook-gate-lbl > [data-nzb-scout-search] { margin-block: 0; }
    [data-nzb-scout-search] > a.abook-btn {
      display: inline-flex;
      align-items: center;
      gap: .4em;
      box-sizing: border-box;
      max-width: 100%;
      white-space: normal;
      font-weight: 650;
      color: #2c1c00;
      background: #f4c15a;
      border-color: #e0a63b;
      box-shadow: 0 0 12px rgb(255 188 61 / 36%);
      text-decoration: none;
    }
    [data-nzb-scout-search] img { flex: none; }
    [data-theme^="light"] [data-nzb-scout-search] > a.abook-btn {
      color: #3d2700;
      background: #ffedbd;
      border-color: #a76b11;
      box-shadow: none;
    }
    [data-nzb-scout-search] > a.abook-btn:hover { filter: brightness(1.06); }
    [data-nzb-scout-search] > a.abook-btn:focus-visible {
      outline: 2px solid #b97814;
      outline-offset: 3px;
    }
  `;
  document.head.append(style);

  function readRelease(body) {
    let header = '';
    let password = '';
    let searchField;
    for (const paragraph of body.querySelectorAll('p')) {
      const label = /^(search|code|password)[\s\u200b]*(?::\s*(.*))?$/i.exec(paragraph.textContent.trim());
      if (!label) continue;
      const next = paragraph.nextElementSibling;
      const code = next?.matches('pre') ? next.querySelector('code')?.textContent.trim() : '';
      const inline = label[2]?.trim();
      const value = inline || code;
      if (label[1].toLowerCase() === 'password') password ||= value || '';
      else if (!header && value) {
        header = value;
        searchField = inline ? paragraph : next;
      }
    }
    return { header, password, searchField };
  }

  function postMetadata(body) {
    const post = body.closest('.Post-body');
    const info = post?.querySelector('.abook-release-info');
    const metadata = { title: '', author: '' };
    let reading = Boolean(info);
    for (const text of (info ?? post)?.innerText?.split('\n') ?? []) {
      const line = text.replace(/^[\s\u200b]+/, '').trimEnd();
      if (/^general information\s*:?$/i.test(line)) {
        reading = true;
        continue;
      }
      if (!reading) continue;
      if (/^(?:(?:file information|(?:book )?description|audible link)\s*:?$|(?:search|code|password)\s*:)/i.test(line)) break;
      const field = /^(title|authors?)\s*:\s*(.+)$/i.exec(line);
      if (!field) continue;
      if (field[1].toLowerCase() === 'title') metadata.title ||= field[2];
      else metadata.author ||= field[2];
      if (metadata.title && metadata.author) break;
    }
    return metadata;
  }

  function discussionAuthor() {
    for (const label of document.querySelectorAll('.abook-rail-specs dt')) {
      if (!/^authors?\s*:?$/i.test(label.textContent.trim())) continue;
      const value = label.nextElementSibling;
      if (value?.matches('dd')) return value.textContent.trim();
    }
    return '';
  }

  function releaseTitle(body) {
    const metadata = postMetadata(body);
    const heading = document.querySelector('.DiscussionHero-title')?.textContent.trim();
    const title = metadata.title || heading || document.title.replace(/\s+-\s+abook\.link$/i, '').trim();
    const author = metadata.author || ((metadata.title || heading) ? discussionAuthor() : '');
    return author && title && !title.startsWith(`${author} - `) ? `${author} - ${title}` : title || author;
  }

  function scan() {
    if (!/^\/d\/\d+(?:[-/]|$)/.test(location.pathname)) {
      document.querySelectorAll(rowSelector).forEach(row => row.remove());
      return;
    }
    for (const body of document.querySelectorAll('.abook-gate .abook-gate-body')) {
      const gate = body.closest('.abook-gate');
      const label = gate.querySelector(':scope > .abook-gate-lbl');
      let row = label?.querySelector(rowSelector) ?? body.querySelector(rowSelector);
      const release = gate.classList.contains('abook-gate-open') && readRelease(body);
      if (!release?.searchField) {
        row?.remove();
        continue;
      }
      const destination = new URL('/search', scoutOrigin);
      const title = releaseTitle(body);
      destination.searchParams.set('header', release.header);
      if (title) destination.searchParams.set('title', title);
      if (release.password) destination.searchParams.set('password', release.password);
      destination.searchParams.set('auto', '1');

      if (!row) {
        row = document.createElement('div');
        row.dataset.nzbScoutSearch = '';
        const link = document.createElement('a');
        link.className = 'abook-btn ghost sm';
        link.target = '_blank';
        link.rel = 'noopener noreferrer';
        const icon = document.createElement('img');
        icon.src = logoURL;
        icon.alt = '';
        icon.width = 20;
        icon.height = 20;
        link.append(icon, 'Search in nzb-scout');
        row.append(link);
      }
      row.firstElementChild.href = destination.href;
      if (label?.querySelector('.abook-gate-badge--open')) {
        if (row.parentElement !== label) label.append(row);
        continue;
      }
      const next = release.searchField.nextElementSibling;
      const anchor = next?.matches('button.abook-copy-btn') ? next : release.searchField;
      if (anchor.nextElementSibling !== row) anchor.after(row);
    }
  }

  let scanQueued = false;
  function queueScan() {
    if (scanQueued) return;
    scanQueued = true;
    requestAnimationFrame(() => {
      scanQueued = false;
      scan();
    });
  }
  new MutationObserver(queueScan).observe(document.body, {
    childList: true,
    subtree: true,
    characterData: true,
    attributes: true,
    attributeFilter: ['class'],
  });
  window.addEventListener('popstate', queueScan);
  scan();
})();
