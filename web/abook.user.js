// ==UserScript==
// @name         nzb-scout for abook.link
// @namespace    nzb-scout
// @version      1.0.18
// @description  Start a search in your nzb-scout server from an unlocked release.
// @match        https://abook.link/*
// @match        __NZB_SCOUT_MATCH__
// @run-at       document-idle
// @grant        GM_getValue
// @grant        GM_setValue
// @grant        GM_addValueChangeListener
// @updateURL    __NZB_SCOUT_SCRIPT_URL__
// @downloadURL  __NZB_SCOUT_SCRIPT_URL__
// ==/UserScript==

(() => {
  'use strict';

  const scoutOrigin = "__NZB_SCOUT_ORIGIN__";
  const USER_SCRIPT_VERSION = '1.0.18';
  const logoURL = "__NZB_SCOUT_LOGO__";
  const rowSelector = '[data-nzb-scout-search]';
  const boardSlug = /^[a-z0-9]+(-[a-z0-9]+)*$/;
  const releaseRows = new WeakMap();
  const railRows = new WeakMap();
  const style = document.createElement('style');
  style.textContent = `
    .abook-gate-lbl:has(> [data-nzb-scout-search]) {
      display: flex;
      align-items: center;
      flex-wrap: wrap;
      gap: .5rem .75rem;
    }
    [data-nzb-scout-search] { margin-block: .5em; max-width: 100%; display: flex; flex-wrap: wrap; gap: .35em; align-items: center; }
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
    .abook-rail-actions > [data-nzb-scout-search] { margin-block: .5em 0; }
    .abook-rail-thanked[hidden] { display: none !important; }
    [data-nzb-scout-search] .abook-modal-open {
      padding-inline: .45em;
      display: inline-flex;
      align-items: center;
      justify-content: center;
    }
    [data-nzb-scout-search] .abook-modal-open svg { display: block; width: 14px; height: 14px; }
    .nzb-scout-modal-backdrop {
      position: fixed;
      inset: 0;
      z-index: 999999;
      background: rgba(10, 14, 20, .62);
      display: flex;
      align-items: center;
      justify-content: center;
      padding: clamp(.5rem, 2vw, 1.5rem);
      box-sizing: border-box;
    }
    .nzb-scout-modal {
      display: flex;
      flex-direction: column;
      width: min(1100px, 100%);
      height: min(860px, 92vh);
      background: #fff;
      border: 2px solid #f4b740;
      border-radius: 10px;
      overflow: hidden;
      box-shadow: 0 18px 60px rgba(0, 0, 0, .55), 0 0 0 1px rgba(16, 42, 46, .9);
    }
    .nzb-scout-modal-chrome {
      flex: none;
      display: flex;
      align-items: center;
      justify-content: space-between;
      gap: .35rem;
      padding: .3rem .45rem .3rem .6rem;
      background: #102a2e;
    }
    .nzb-scout-modal-brand {
      display: flex;
      align-items: center;
      gap: .4rem;
      color: #e8e2d0;
      font-size: 13px;
      font-weight: 650;
      letter-spacing: .02em;
    }
    .nzb-scout-modal-brand img { display: block; width: 18px; height: 18px; }
    .nzb-scout-modal-actions { display: flex; gap: .35rem; }
    .nzb-scout-modal-chrome button {
      appearance: none;
      border: 1px solid rgba(255, 255, 255, .35);
      background: transparent;
      color: #fff;
      border-radius: 6px;
      font: inherit;
      font-size: 13px;
      line-height: 1;
      padding: .35rem .6rem;
      cursor: pointer;
    }
    .nzb-scout-modal-chrome button:hover { background: rgba(255, 255, 255, .14); }
    .nzb-scout-modal iframe {
      flex: 1 1 auto;
      width: 100%;
      border: 0;
      display: block;
      background: #fff;
    }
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
    [data-nzb-scout-signin] {
      margin: 2rem auto;
      max-width: 34rem;
      padding: 1rem 1.25rem;
      border: 1px solid rgb(127 127 127 / 35%);
      border-radius: 12px;
      text-align: center;
    }
    [data-nzb-scout-signin] p { margin: 0 0 .75rem; }
  `;
  document.head.append(style);

  function readReleases(body) {
    const releases = [];
    let current;
    let bookTitle = '';
    let passwordPending = false;
    const labelFor = (text) => /^(search(?:\s+key)?|code|password)[\s\u200b]*(?::\s*(.*))?$/i.exec(text.trim());
    const addField = (kind, value, field, placement = field) => {
      if (kind === 'password') passwordPending = true;
      else if (kind.startsWith('search')) passwordPending = false;
      if (!value) return;
      if (passwordPending) {
        if (current) current.password ||= value;
        passwordPending = false;
      } else {
        current = { header: value, password: '', bookTitle, searchField: field, placement };
        releases.push(current);
      }
    };
    for (const element of body.querySelectorAll('table, p')) {
      if (element.closest('.abook-gate-body') !== body) continue;
      if (element.matches('table')) {
        if (element.parentElement === body) {
          const fields = [];
          for (const row of element.rows) {
            const cells = Array.from(row.cells);
            if (cells.length < 2) continue;
            const label = labelFor(cells[0].textContent);
            if (label) {
              const valueCell = cells[cells.length - 1];
              const value = valueCell.querySelector('strong, code')?.textContent.trim() || valueCell.textContent.trim();
              fields.push({ kind: label[1].toLowerCase(), value, row });
            }
          }
          if (fields.length) {
            for (const field of fields) addField(field.kind, field.value, field.row, element);
          } else {
            bookTitle = element.querySelector('td strong')?.textContent.trim() ?? '';
            current = undefined;
            passwordPending = false;
          }
        }
        continue;
      }
      const label = labelFor(element.textContent);
      if (!label) continue;
      const kind = label[1].toLowerCase();
      const next = element.nextElementSibling;
      const code = next?.matches('pre') ? next.querySelector('code')?.textContent.trim() : '';
      const inline = label[2]?.trim();
      addField(kind, inline || code, inline ? element : next);
    }
    return releases;
  }

  // innerText forces synchronous layout; walk the DOM instead and treat <br> as a line break.
  function textLines(element) {
    const lines = [''];
    const walker = document.createTreeWalker(element, NodeFilter.SHOW_ELEMENT | NodeFilter.SHOW_TEXT);
    for (let node = walker.nextNode(); node; node = walker.nextNode()) {
      if (node.nodeType === Node.TEXT_NODE) lines[lines.length - 1] += node.nodeValue;
      else if (node.tagName === 'BR') lines.push('');
      else if (/^(P|DIV|TR|LI|H[1-6]|TABLE|UL|OL|PRE|BLOCKQUOTE)$/.test(node.tagName)) {
        if (lines[lines.length - 1] !== '') lines.push('');
      }
    }
    return lines;
  }

  function postMetadata(body) {
    const post = body.closest('.Post-body');
    const info = post?.querySelector('.abook-release-info');
    const metadata = { title: '', author: '' };
    let reading = Boolean(info);
    for (const text of (info ?? post) ? textLines(info ?? post) : []) {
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

  function releaseTitle(body, bookTitle) {
    const metadata = postMetadata(body);
    const heading = document.querySelector('.DiscussionHero-title')?.textContent.trim();
    const title = bookTitle || metadata.title || heading || document.title.replace(/\s+-\s+abook\.link$/i, '').trim();
    const author = metadata.author || ((bookTitle || metadata.title || heading) ? discussionAuthor() : '');
    return author && title && !title.startsWith(`${author} - `) ? `${author} - ${title}` : title || author;
  }

  function assignedBoard(tags) {
    if (!Array.isArray(tags) || tags.some(tag => !tag?.attributes)) return '';
    const boards = tags.filter(({ attributes, relationships }) => !attributes.isHidden &&
      (attributes.isPrimary || attributes.isChild || relationships?.parent?.data?.id));
    const parents = new Set(boards.map(tag => tag.relationships?.parent?.data?.id));
    const leaves = boards.filter(tag => !parents.has(tag.id));
    const slug = leaves.length === 1 ? leaves[0].attributes.slug : '';
    return typeof slug === 'string' && slug.length <= 128 && boardSlug.test(slug) ? slug : '';
  }

  function initialDiscussion() {
    try {
      return JSON.parse(document.querySelector('#flarum-json-payload')?.textContent ?? '{}').apiDocument;
    } catch {
      return undefined;
    }
  }

  const initial = initialDiscussion();

  function discussionBoard(id) {
    // Flarum keeps the current model in its page state after client-side navigation.
    const model = typeof app === 'undefined' ? undefined : app?.current?.get?.('discussion');
    if (model?.id?.() === id && typeof model.tags === 'function') {
      const tags = model.tags();
      if (Array.isArray(tags)) return assignedBoard(tags.map(tag => tag?.data));
    }
    if (initial?.data?.type !== 'discussions' || initial.data.id !== id) return '';
    const links = initial.data.relationships?.tags?.data;
    if (!Array.isArray(links) || !Array.isArray(initial.included)) return '';
    return assignedBoard(links.map(({ type, id }) =>
      type === 'tags' ? initial.included.find(tag => tag.type === type && tag.id === id) : undefined));
  }

  function releaseHref(body, release, sourceURL, sourceBoard) {
    const destination = new URL('/search', scoutOrigin);
    const title = releaseTitle(body, release.bookTitle);
    destination.searchParams.set('header', release.header);
    if (title) destination.searchParams.set('title', title);
    if (release.password) destination.searchParams.set('password', release.password);
    destination.searchParams.set('auto', '1');
    destination.searchParams.set('source_url', sourceURL);
    if (sourceBoard) destination.searchParams.set('source_board', sourceBoard);
    return destination.href;
  }

  let openModal = null;

  function closeModal() {
    if (!openModal) return;
    clearTimeout(openModal.timer);
    document.removeEventListener('keydown', openModal.onEscape);
    openModal.backdrop.remove();
    openModal = null;
  }

  function showModal(searchUrl) {
    closeModal();
    const backdrop = document.createElement('div');
    backdrop.className = 'nzb-scout-modal-backdrop';
    const modal = document.createElement('div');
    modal.className = 'nzb-scout-modal';
    modal.setAttribute('role', 'dialog');
    modal.setAttribute('aria-label', 'nzb-scout search');
    const chrome = document.createElement('div');
    chrome.className = 'nzb-scout-modal-chrome';
    const expand = document.createElement('button');
    expand.type = 'button';
    expand.textContent = 'Open in tab \u2197';
    const close = document.createElement('button');
    close.type = 'button';
    close.textContent = '\u00d7 Close';
    const frame = document.createElement('iframe');
    const embedUrl = new URL(searchUrl);
    embedUrl.searchParams.set('embed', '1');
    frame.src = embedUrl.href;
    const brand = document.createElement('div');
    brand.className = 'nzb-scout-modal-brand';
    const brandLogo = document.createElement('img');
    brandLogo.src = logoURL;
    brandLogo.alt = '';
    brand.append(brandLogo, 'nzb-scout');
    const actions = document.createElement('div');
    actions.className = 'nzb-scout-modal-actions';
    actions.append(expand, close);
    chrome.append(brand, actions);
    modal.append(chrome, frame);
    backdrop.append(modal);
    backdrop.addEventListener('click', (event) => { if (event.target === backdrop) closeModal(); });
    close.addEventListener('click', closeModal);
    expand.addEventListener('click', () => {
      const destination = new URL(openModal?.path ? `${scoutOrigin}${openModal.path}` : searchUrl);
      destination.searchParams.delete('embed');
      window.open(destination.href, '_blank', 'noopener,noreferrer');
      closeModal();
    });
    const onEscape = (event) => {
      if (event.key === 'Escape') closeModal();
    };
    document.addEventListener('keydown', onEscape);
    document.body.append(backdrop);
    const state = { backdrop, timer: 0, onEscape, path: null };
    state.timer = setTimeout(() => {
      if (openModal === state) {
        closeModal();
        window.open(searchUrl, '_blank', 'noopener,noreferrer');
      }
    }, 5000);
    openModal = state;
  }

  window.addEventListener('message', (event) => {
    if (!openModal || event.origin !== scoutOrigin) return;
    const data = event.data;
    if (!data || data.source !== 'nzb-scout') return;
    if (data.kind === 'ready') clearTimeout(openModal.timer);
    if (data.kind === 'close') closeModal();
    if (data.kind === 'navigate' && typeof data.path === 'string' && data.path.startsWith('/')) openModal.path = data.path;
  });

  function searchRow(row) {
    if (!row) {
      row = document.createElement('div');
      row.dataset.nzbScoutSearch = '';
      const link = document.createElement('a');
      link.className = 'abook-btn ghost sm';
      link.target = '_blank';
      link.rel = 'noopener noreferrer';
      link.addEventListener('click', (event) => {
        if (event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
        event.preventDefault();
        window.open(link.href, '_blank', 'noopener,noreferrer');
      });
      const icon = document.createElement('img');
      icon.src = logoURL;
      icon.alt = '';
      icon.width = 20;
      icon.height = 20;
      link.append(icon, 'Search in nzb-scout');
      const modalButton = document.createElement('button');
      modalButton.type = 'button';
      modalButton.className = 'abook-btn ghost sm abook-modal-open';
      modalButton.title = 'Search here';
      modalButton.setAttribute('aria-label', 'Search here in a modal');
      modalButton.innerHTML = '<svg viewBox="0 0 16 16" fill="none" aria-hidden="true"><circle cx="8" cy="8" r="6" stroke="currentColor" stroke-width="1.3" opacity=".85"/><circle cx="8" cy="8" r="2.8" stroke="currentColor" stroke-width="1" opacity=".45"/><path d="M8 8l4.2-4" stroke="#e0a63b" stroke-width="1.7" stroke-linecap="round"/><circle cx="8" cy="8" r="1.1" fill="currentColor"/><circle cx="11.9" cy="4.3" r="1.3" fill="#e0a63b"/></svg>';
      modalButton.addEventListener('click', () => showModal(link.href));
      row.append(link, modalButton);
    }
    return row;
  }

  function renderRelease(body, label, release, sourceURL, sourceBoard, row) {
    row = searchRow(row);
    row.firstElementChild.href = releaseHref(body, release, sourceURL, sourceBoard);
    if (label?.querySelector('.abook-gate-badge--open')) {
      if (row.parentElement !== label) label.append(row);
    } else {
      const placement = release.placement ?? release.searchField;
      const next = placement.nextElementSibling;
      const anchor = next?.matches('button.abook-copy-btn') ? next : placement;
      if (anchor.nextElementSibling !== row) anchor.after(row);
    }
    return row;
  }

  const sessionKey = 'abook-session:' + scoutOrigin;
  const sessionEvent = 'nzb-scout:abook-session';
  const sessionRequest = 'nzb-scout:request-abook-session';

  function forumSession(page) {
    try {
      const session = JSON.parse(page.querySelector('#flarum-json-payload')?.textContent ?? '{}').session;
      if (session && Object.hasOwn(session, 'userId')) {
        const id = session.userId;
        if (id === 0 || id === '0' || id === null) return 'signed-out';
        if ((Number.isSafeInteger(id) && id > 0) ||
            (typeof id === 'string' && /^[1-9][0-9]*$/.test(id))) return 'signed-in';
      }
    } catch { /* fall back to the forum navigation */ }
    if (page.querySelector('.abook-nav--guest, .abook-guest-btn')) return 'signed-out';
    if (page.querySelector('.abook-nav--member')) return 'signed-in';
    return null;
  }

  async function fetchForumSession() {
    try {
      const response = await fetch('/', { credentials: 'same-origin', cache: 'no-store' });
      if (!response.ok) return null;
      const page = new DOMParser().parseFromString(await response.text(), 'text/html');
      return forumSession(page);
    } catch {
      return null;
    }
  }

  function saveForumSession(state) {
    if (typeof GM_setValue !== 'function') return;
    try {
      GM_setValue(sessionKey, state ? { state, at: Date.now() } : null);
    } catch { /* storage unavailable */ }
  }

  function watchCatalogueSession() {
    if (typeof GM_getValue !== 'function') return;
    function report() {
      try {
        const status = GM_getValue(sessionKey, null);
        const detail = status ? { state: status.state, at: status.at } : null;
        window.dispatchEvent(new CustomEvent(sessionEvent, { detail: JSON.stringify(detail) }));
      } catch { /* storage unavailable */ }
    }
    window.addEventListener(sessionRequest, report);
    document.addEventListener('visibilitychange', () => { if (!document.hidden) report(); });
    if (typeof GM_addValueChangeListener === 'function') GM_addValueChangeListener(sessionKey, report);
    report();
  }

  const returnKey = 'nzb-scout:return-to';
  const returnTTL = 15 * 60 * 1000;

  function missingDiscussion() {
    if (!/^\/d\/[1-9][0-9]{0,19}(?:[-/]|$)/.test(location.pathname)) return false;
    if (document.querySelector('.PostStream, .DiscussionHero')) return false;
    return /could not be found/i.test(document.querySelector('.container')?.innerText ?? '');
  }

  function signInCard() {
    let card = document.querySelector('[data-nzb-scout-signin]');
    if (card) return card;
    card = document.createElement('div');
    card.dataset.nzBScoutSignin = '';
    const note = document.createElement('p');
    note.textContent = 'This discussion is for abook.link members. You\u2019re signed out, so the forum shows a not-found page.';
    const button = document.createElement('button');
    button.type = 'button';
    button.className = 'abook-btn';
    button.textContent = 'Sign in to abook.link';
    button.addEventListener('click', () => {
      try {
        localStorage.setItem(returnKey, JSON.stringify({ url: location.href.split('#')[0], at: Date.now() }));
      } catch { /* storage unavailable */ }
      location.href = '/';
    });
    card.append(note, button);
    (document.querySelector('.container') ?? document.body).append(card);
    return card;
  }

  let signInPath = '';
  function maybeSignInCard() {
    if (signInPath === location.pathname) return;
    signInPath = location.pathname;
    fetchForumSession().then(session => {
      if (session) saveForumSession(session);
      if (session === 'signed-out' && missingDiscussion()) signInCard();
      else document.querySelector('[data-nzb-scout-signin]')?.remove();
    });
  }

  function watchReturn() {
    const clear = () => { try { localStorage.removeItem(returnKey); } catch { /* ignore */ } };
    let target = '';
    try {
      const saved = JSON.parse(localStorage.getItem(returnKey) ?? 'null');
      if (saved && typeof saved.url === 'string' && saved.url.startsWith(`${location.origin}/d/`) &&
          Date.now() - saved.at < returnTTL) target = saved.url;
    } catch { /* ignore */ }
    if (!target || location.href.split('#')[0] === target) { clear(); return; }
    const timer = setInterval(() => {
      let saved;
      try { saved = JSON.parse(localStorage.getItem(returnKey) ?? 'null'); } catch { saved = null; }
      if (!saved || Date.now() - saved.at >= returnTTL) { clearInterval(timer); return; }
      fetchForumSession().then(session => {
        if (session !== 'signed-in') return;
        saveForumSession(session);
        clearInterval(timer);
        clear();
        location.replace(saved.url);
      });
    }, 2000);
  }

  function scan() {
    if (missingDiscussion()) {
      maybeSignInCard();
      return;
    }
    document.querySelector('[data-nzb-scout-signin]')?.remove();
    const discussion = /^\/d\/([1-9][0-9]{0,19})(?:[-/]|$)/.exec(location.pathname);
    if (location.origin !== 'https://abook.link' || !discussion) {
      document.querySelectorAll(rowSelector).forEach(row => row.remove());
      return;
    }
    const sourceBoard = discussionBoard(discussion[1]);
    const postReleases = new Map();
    const postScope = (element) => element.closest('.PostStream-item') ?? element.closest('.Post-body');
    for (const gate of document.querySelectorAll('.abook-gate')) {
      const body = gate.querySelector('.abook-gate-body');
      const releases = body?.closest('.abook-gate') === gate && gate.classList.contains('abook-gate-open') ? readReleases(body) : [];
      const label = releases.length === 1 ? gate.querySelector(':scope > .abook-gate-lbl') : null;
      const post = gate.closest('.PostStream-item[data-number]')?.dataset.number;
      const postPath = /^[1-9][0-9]{0,19}$/.test(post ?? '') ? `/${post}` : '';
      const sourceURL = `${location.origin}/d/${discussion[1]}${postPath}`;
      const previous = releaseRows.get(gate) ?? new Map();
      const rows = new Map();
      const scope = postScope(gate);
      if (scope && releases.length) {
        const entries = postReleases.get(scope) ?? [];
        for (const release of releases) entries.push({ body, release, sourceURL });
        postReleases.set(scope, entries);
      }
      for (const release of releases) {
        const field = release.searchField;
        rows.set(field, renderRelease(body, label, release, sourceURL, sourceBoard, previous.get(field)));
      }
      for (const [field, row] of previous) if (!rows.has(field)) row.remove();
      releaseRows.set(gate, rows);
    }
    for (const rail of document.querySelectorAll('.abook-showcase-rail')) {
      const thanked = rail.querySelector('.abook-rail-thanked');
      const layout = rail.closest('.abook-showcase-layout');
      let entries;
      if (layout) {
        entries = [];
        for (const [scope, list] of postReleases) if (layout.contains(scope)) entries.push(...list);
      } else {
        entries = postReleases.get(postScope(rail));
      }
      const previous = railRows.get(rail);
      if (!thanked || !entries || entries.length !== 1) {
        previous?.remove();
        if (thanked?.dataset.nzbScoutRailSwap) {
          thanked.hidden = false;
          delete thanked.dataset.nzbScoutRailSwap;
        }
        continue;
      }
      const { body, release, sourceURL } = entries[0];
      const row = searchRow(previous);
      row.firstElementChild.href = releaseHref(body, release, sourceURL, sourceBoard);
      if (row.nextElementSibling !== thanked) thanked.before(row);
      thanked.hidden = true;
      thanked.dataset.nzbScoutRailSwap = '';
      railRows.set(rail, row);
    }
  }

  if (location.origin === scoutOrigin) {
    document.documentElement.dataset.nzbScoutUserscriptVersion = USER_SCRIPT_VERSION;
    if (location.pathname === '/abook') watchCatalogueSession();
    else reportInstall();
    return;
  }
  if (location.origin !== 'https://abook.link') return;

  if (new URLSearchParams(location.search).get('nzb_scout_check') === '1') {
    void fetchForumSession().then(saveForumSession);
  } else {
    const session = forumSession(document);
    if (session) saveForumSession(session);
  }

  function ownUI(element) {
    return element instanceof Element && Boolean(element.closest('[data-nzb-scout-search], .nzb-scout-modal-backdrop, [data-nzb-scout-signin]'));
  }

  // Most forum mutations are irrelevant to releases: our own injected UI, text churn
  // (timestamps, counters) outside release areas, and attribute noise elsewhere.
  // Structural edits are scan-worthy conservatively, since posts render lazily.
  function scanWorthy(mutations) {
    for (const mutation of mutations) {
      const element = mutation.target instanceof Element ? mutation.target : mutation.target.parentElement;
      if (!element || ownUI(element)) continue;
      const releaseArea = element.closest('.abook-gate, .abook-showcase-rail, .PostStream-item');
      if (mutation.type === 'attributes') {
        if (releaseArea) return true;
        continue;
      }
      if (mutation.type === 'characterData') {
        if (element.closest('.abook-gate, .abook-showcase-rail')) return true;
        continue;
      }
      // childList: leaf text swaps are irrelevant; element insertions may be new posts.
      if (releaseArea) return true;
      if ([...mutation.addedNodes, ...mutation.removedNodes].some((node) => node.nodeType === 1)) return true;
    }
    return false;
  }

  let scanQueued = false;
  let scanCount = 0;
  function queueScan() {
    if (scanQueued) return;
    scanQueued = true;
    requestAnimationFrame(() => {
      scanQueued = false;
      scan();
      scanCount += 1;
      document.documentElement.dataset.nzbScoutScans = String(scanCount);
    });
  }
  new MutationObserver((mutations) => {
    if (scanWorthy(mutations)) queueScan();
  }).observe(document.body, {
    childList: true,
    subtree: true,
    characterData: true,
    attributes: true,
    attributeFilter: ['class'],
  });
  window.addEventListener('popstate', queueScan);

  function reportInstall(attempt = 0) {
    if (location.origin !== scoutOrigin || location.pathname !== '/user-script') return;
    const status = document.querySelector('[data-userscript-status]');
    if (status) {
      status.dataset.userscriptState = 'installed';
      status.textContent = `Installed — userscript v${USER_SCRIPT_VERSION}`;
      return;
    }
    const delays = [300, 1000, 2500];
    if (attempt < delays.length) setTimeout(() => reportInstall(attempt + 1), delays[attempt]);
  }
  watchReturn();
  scan();
})();
