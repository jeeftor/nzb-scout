// ==UserScript==
// @name         nzb-scout for abook.link
// @namespace    nzb-scout
// @version      1.0.0
// @description  Open unlocked release details in your nzb-scout Search form.
// @match        https://abook.link/*
// @run-at       document-idle
// @grant        none
// ==/UserScript==

(() => {
  'use strict';

  const scoutOrigin = "__NZB_SCOUT_ORIGIN__";
  const linkSelector = 'a[data-nzb-scout-search]';

  function readRelease(body) {
    let header = '';
    let password = '';
    for (const paragraph of body.querySelectorAll('p')) {
      const label = /^(search|code|password)[\s\u200b]*(?::\s*(.*))?$/i.exec(paragraph.textContent.trim());
      if (!label) continue;
      const next = paragraph.nextElementSibling;
      const code = next?.matches('pre') ? next.querySelector('code')?.textContent.trim() : '';
      const value = label[2]?.trim() || code;
      if (label[1].toLowerCase() === 'password') password ||= value || '';
      else header ||= value || '';
    }
    return { header, password };
  }

  function releaseTitle() {
    const title = document.querySelector('.DiscussionHero-title')?.textContent.trim();
    if (!title) return document.title.replace(/\s+-\s+abook\.link$/i, '').trim();
    for (const label of document.querySelectorAll('.abook-rail-specs dt')) {
      if (!/^authors?\s*:?$/i.test(label.textContent.trim())) continue;
      const value = label.nextElementSibling;
      const author = value?.matches('dd') ? value.textContent.trim() : '';
      return author ? `${author} - ${title}` : title;
    }
    return title;
  }

  function scan() {
    if (!/^\/d\/\d+(?:[-/]|$)/.test(location.pathname)) {
      document.querySelectorAll(linkSelector).forEach(link => link.remove());
      return;
    }
    const title = releaseTitle();
    for (const body of document.querySelectorAll('.abook-gate .abook-gate-body')) {
      const existing = body.querySelector(linkSelector);
      const release = body.closest('.abook-gate-open') && readRelease(body);
      if (!release?.header) {
        existing?.remove();
        continue;
      }
      const destination = new URL('/search', scoutOrigin);
      destination.searchParams.set('header', release.header);
      if (title) destination.searchParams.set('title', title);
      if (release.password) destination.searchParams.set('password', release.password);
      destination.searchParams.set('auto', '0');

      if (existing) {
        existing.href = destination.href;
        continue;
      }
      const link = document.createElement('a');
      link.href = destination.href;
      link.textContent = 'Search in nzb-scout';
      link.className = 'abook-btn ghost sm';
      link.target = '_blank';
      link.rel = 'noopener noreferrer';
      link.dataset.nzbScoutSearch = '';
      body.append(link);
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
