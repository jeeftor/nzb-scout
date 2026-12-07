# Overview

## Purpose
Posts on Usenet are often shared as a **header** (the subject token), a **title** and a **password**, sometimes wrapped in an `nzblnk://` link. Turning that into a download means:
1. finding the post on an indexer, or scanning the newsgroups directly;
2. building an NZB;
3. handing it to SABnzbd with the right password.

[nzb-monkey-go](https://github.com/Tensai75/nzb-monkey-go) does this as a desktop CLI. nzb-scout does it as a self-hosted web app and API. It serves two kinds of use equally:
- a **web UI** for manual input, with live progress across every search engine;
- **query-string URLs** (`/search?header=…&title=…&password=…`) for links, bookmarklets and scripts.

## Goals
- One static Go binary that serves the UI, the REST API, SSE and the query-string entry points.
- Search engines:
  - Easynews search API
  - NZBIndex
  - BinSearch
  - direct NNTP header search
  - NZBKing (adapter present, off by default)
- An optional completeness check of the NZB's articles against your own NNTP providers.
- Handoff to SABnzbd: category, priority, paused, password and job name.
- Search history and an NZB cache that survive restarts.
- Runs in a `scratch` container: read-only root filesystem, non-root user, a single writable `/data`.

## Non-goals (v1)
- User accounts or roles. Access control belongs to a reverse proxy in front of the app, with forward-auth.
- Acting as a Newznab indexer for Sonarr/Radarr. This may come later.
- Downloaders other than SABnzbd.
- Downloading, repairing or unpacking articles.

## Glossary
| Term | Meaning |
|---|---|
| **Header** | The subject token that identifies a post, usually a random-looking string. It's the primary search key. |
| **Engine** | One search backend (an indexer website, the Easynews API, or a direct NNTP scan). |
| **Job** | One search request, fanned out to engines. |
| **Result** | One candidate post returned by an engine. |
| **Provider** | An NNTP server account, used for direct search and completeness checks. |
| **NZBLNK** | The `nzblnk://?t=&h=&p=&g=&d=` link format ([nzblnk.info](https://nzblnk.info/)). |
