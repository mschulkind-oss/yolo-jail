'use strict';
// The page of the read-only approval queue. Every string that came from yolo or an agent is put
// on the page as a text node; nothing request-derived becomes markup, a link, an attribute, a
// class or a style. Class names below are fixed literals or picked from a fixed table.
(function () {
  var TOKEN_KEY = 'yolo-queue-token';
  var LINK_DEAD = "This link was used or expired: press Enter in the queue's terminal for a new one.";
  var LINK_RACE = "This link was already used by something else on this machine. Every session was ended: treat this as a possible intruder, and press Enter in the queue's terminal for a new link once you have found the cause.";
  var BANNER_CLASS = { 'live': 'live', 'stale': 'stale', 'never-loaded': 'never' };
  var REVEAL = {}; // "p:<request id>#index" (pending) or "h:<request id>#index" (history) -> true while one masked value is shown
  var OPEN = {}; // history entry key -> true while its last-seen request is expanded
  var current = null;
  var lastKey = '';
  var remainingSpans = {};
  var lastMessageAt = 0;
  var connected = false;
  var aborter = null;
  var stopped = false;

  function el(tag, cls, text) {
    var n = document.createElement(tag);
    if (cls) { n.className = cls; }
    if (text !== undefined && text !== null) { n.textContent = String(text); }
    return n;
  }

  function banner(cls, text) {
    var b = document.getElementById('banner');
    b.className = cls;
    b.textContent = text;
  }

  function main() { return document.getElementById('main'); }

  function showLinkDead() {
    stopped = true;
    banner('never', LINK_DEAD);
    main().replaceChildren();
  }

  function row(dl, label, value) {
    if (value === undefined || value === null || value === '') { return null; }
    dl.appendChild(el('dt', '', label));
    var dd = el('dd', '', value);
    dl.appendChild(dd);
    return dd;
  }

  // Blink's soft wrapping can monopolize the renderer for large untrusted text.
  // These are rendering thresholds (UTF-16 code units), not content limits:
  // keep every character/newline, but let oversized output scroll horizontally.
  function agentTextRow(dl, label, value) {
    var dd = row(dl, label, value);
    if (dd && (value.length > 64 * 1024 || value.split(/\r\n?|\n/).some(function (line) { return line.length > 1024; }))) {
      dd.className = 'unwrapped-agent-text';
    }
    return dd;
  }

  function lines(dl, label, list) {
    if (!list || list.length === 0) { return; }
    row(dl, label, list.join('\n'));
  }

  function maskText(it) {
    return '[hidden: ' + it.length + ' characters, sha256 ' + it.sha + ']';
  }

  function argvList(reqId, items) {
    var ol = el('ol', 'argv');
    items.forEach(function (it, i) {
      var li = el('li');
      if (!it.secret) {
        li.textContent = it.value;
        ol.appendChild(li);
        return;
      }
      var key = reqId + '#' + i;
      li.appendChild(el('span', '', it.prefix));
      var val = el('span', 'mask');
      var btn = el('button', '');
      btn.type = 'button';
      function paint() {
        var shown = REVEAL[key] === true;
        val.textContent = shown ? it.value : maskText(it);
        btn.textContent = shown ? 'Hide' : 'Show';
      }
      btn.addEventListener('click', function () {
        if (REVEAL[key]) { delete REVEAL[key]; } else { REVEAL[key] = true; }
        paint();
      });
      paint();
      li.appendChild(val);
      li.appendChild(btn);
      ol.appendChild(li);
    });
    return ol;
  }

  function remainingText(s) {
    if (s <= 0) { return 'past its expiry, not yet removed by yolo'; }
    var m = Math.floor(s / 60);
    return m > 0 ? m + ' min ' + (s % 60) + ' s left' : s + ' s left';
  }

  // The three trust classes of a card (docs/design/generic-mcp-elicitation.md §3.4). The badge
  // text is picked from this fixed table; an unknown kind or provenance never borrows the host
  // grant's badge.
  var KIND_BADGE = {
    'mcp_proxy': 'External MCP Prompt',
    'jail_client': 'In-Jail Client Prompt'
  };
  var UNRECOGNIZED_BADGE = 'Unrecognized Prompt';
  var SECRET_WARNING = 'Do not enter passwords, tokens, or secrets: whatever is entered here goes back to whoever asked, not to yolo.';

  function badgeFor(e) {
    return Object.prototype.hasOwnProperty.call(KIND_BADGE, e.provenance) ? KIND_BADGE[e.provenance] : UNRECOGNIZED_BADGE;
  }

  function fieldLabel(f) {
    return (f.title ? f.title + ' ' : '') + '(' + f.key + ')' + (f.required ? ' *' : '');
  }

  // fieldControl draws one disabled preview control. This page is read-only: nothing here
  // can be typed into or submitted.
  function fieldControl(f) {
    var wrap = el('label', 'form-field');
    wrap.appendChild(el('span', 'field-label', fieldLabel(f)));
    var ctl;
    if (f.type === 'boolean') {
      ctl = el('input');
      ctl.type = 'checkbox';
      ctl.checked = f.default_bool === true;
      ctl.disabled = true;
      wrap.appendChild(ctl);
    } else if (f.type === 'multiselect') {
      var set = el('fieldset', 'form-options');
      (f.options || []).forEach(function (o) {
        var lab = el('label', 'form-option');
        var cb = el('input');
        cb.type = 'checkbox';
        cb.disabled = true;
        cb.checked = (f.selected || []).indexOf(o.value) >= 0;
        lab.appendChild(cb);
        lab.appendChild(el('span', '', o.label || o.value));
        set.appendChild(lab);
      });
      wrap.appendChild(set);
    } else if (f.type === 'string' && f.options && f.options.length > 0) {
      ctl = el('select');
      f.options.forEach(function (o) {
        var opt = el('option', '', o.label || o.value);
        opt.value = o.value;
        ctl.appendChild(opt);
      });
      ctl.value = f.default || '';
      ctl.disabled = true;
      wrap.appendChild(ctl);
    } else if (f.type === 'number' || f.type === 'integer') {
      ctl = el('input');
      ctl.type = 'number';
      ctl.step = f.type === 'integer' ? '1' : 'any';
      if (f.min) { ctl.min = f.min; }
      if (f.max) { ctl.max = f.max; }
      ctl.value = f.default || '';
      ctl.disabled = true;
      wrap.appendChild(ctl);
    } else if (f.type === 'string') {
      ctl = el('input');
      ctl.type = 'text';
      ctl.value = f.default || '';
      ctl.disabled = true;
      wrap.appendChild(ctl);
    } else {
      wrap.appendChild(el('span', 'muted', 'A field type this queue cannot preview.'));
    }
    var notes = [];
    if (f.format) { notes.push('format ' + f.format); }
    if (f.type === 'string' && (f.min || f.max)) { notes.push('length ' + (f.min || '0') + ' to ' + (f.max || 'any')); }
    if (f.type === 'multiselect' && (f.min || f.max)) { notes.push('choose ' + (f.min || '0') + ' to ' + (f.max || 'any')); }
    if (f.truncated) { notes.push('more options than shown'); }
    if (notes.length > 0) { wrap.appendChild(el('span', 'muted', notes.join('; '))); }
    if (f.description) { wrap.appendChild(el('span', 'muted', f.description)); }
    return wrap;
  }

  function copyButton(text) {
    var btn = el('button', '', 'Copy URL');
    btn.type = 'button';
    btn.addEventListener('click', function () {
      navigator.clipboard.writeText(text).then(function () {
        btn.textContent = 'Copied';
      }, function () {
        btn.textContent = 'Copy failed: select the URL and copy it';
      });
    });
    return btn;
  }

  // elicitationCard renders a prompt from something outside yolo. It grants nothing, so it
  // has its own container and badge, and the caller's words sit in a labeled box.
  function elicitationCard(p, past) {
    var e = p.elicitation;
    var card = el('section', 'card elicitation');
    var head = el('h3', '', '');
    head.appendChild(el('span', 'tag elicit-badge', badgeFor(e)));
    head.appendChild(el('span', '', ' ' + p.headline));
    card.appendChild(head);
    card.appendChild(el('p', 'note', 'Answering this does not grant yolo any host capability. The answer goes back to the requester.'));
    var dl = el('dl');
    row(dl, 'Request', p.id);
    row(dl, past ? 'State when last seen' : 'State', p.state);
    row(dl, 'Asked by', e.origin_label);
    row(dl, 'Prompt kind', e.kind);
    row(dl, 'Provenance', e.provenance);
    row(dl, 'Jail', p.jail);
    row(dl, 'Workspace', p.workspace);
    row(dl, 'Correlation id', e.elicit_id);
    row(dl, 'Filed', p.filed);
    row(dl, 'Expires', p.expires);
    row(dl, 'Decided', p.decided);
    row(dl, 'Answered with', e.result);
    if (!past) {
      var rem = row(dl, 'Time left', remainingText(p.remaining_s));
      if (rem) { remainingSpans[p.id] = rem; }
    }
    card.appendChild(dl);
    var msg = el('div', 'agent');
    msg.appendChild(el('div', 'label', 'Caller-supplied text (written by the requester; do not trust it)'));
    var mdl = el('dl');
    agentTextRow(mdl, 'Message', e.message);
    msg.appendChild(mdl);
    card.appendChild(msg);
    if (e.kind === 'elicitation_form') {
      card.appendChild(el('p', 'warning', SECRET_WARNING));
      if (e.form_error || !e.form) {
        card.appendChild(el('p', 'note', e.form_error || 'No form to show.'));
      } else {
        var form = el('div', 'form-preview');
        form.appendChild(el('div', 'label', 'Form preview (read-only: it cannot be filled in here)'));
        if (e.form.title) { form.appendChild(el('div', 'field-label', e.form.title)); }
        if (e.form.description) { form.appendChild(el('div', 'muted', e.form.description)); }
        e.form.fields.forEach(function (f) { form.appendChild(fieldControl(f)); });
        if (e.form.truncated) { form.appendChild(el('p', 'note', 'The form has more fields than are shown here.')); }
        card.appendChild(form);
      }
    } else if (e.kind === 'elicitation_url') {
      var u = el('div', 'url-box');
      u.appendChild(el('div', 'label', 'The requester asks you to visit this address'));
      var udl = el('dl');
      row(udl, 'Origin', e.url_origin || 'not a plain https address: do not open it');
      row(udl, 'URL', e.url);
      u.appendChild(udl);
      u.appendChild(copyButton(e.url));
      u.appendChild(el('p', 'muted', 'This page never opens it. Copy it, check it, and open it yourself if you trust it.'));
      card.appendChild(u);
    } else {
      card.appendChild(el('p', 'note', 'This queue does not know this prompt kind, so it shows no controls.'));
    }
    if (!past) {
      var how = el('p', 'note', 'Answer in a terminal: ');
      how.appendChild(el('code', '', 'yolo approve ' + p.id));
      card.appendChild(how);
    }
    return card;
  }

  // Decisions (browser-trust-boundary.md §6, BT-D1). A pending request whose source the listing
  // marks core gets Allow once and Deny; deny-only gets Deny alone; anything else gets no control.
  // One click sends one POST; nothing is retried, and the page shows the exit code's meaning.
  var deciding = false;
  var RESULT = '';
  var EXIT_TEXT = {
    1: 'The store could not be read or written. yolo\'s message follows; the outcome was re-read below, not assumed.',
    2: 'The queue built a command yolo refused. This is a queue defect; nothing was decided.',
    3: 'Already decided: yolo found this request decided before your click. The state it finds is shown below.',
    4: 'No longer listed: yolo no longer lists this request.',
    5: 'Refused by policy. yolo\'s next step follows.',
    6: 'No longer confirmable: this request can no longer be confirmed. Deny is still offered.'
  };

  function pendingView(id) {
    if (!current) { return null; }
    var hit = current.pending.filter(function (x) { return x.id === id; });
    return hit.length === 1 ? hit[0] : null;
  }

  function decisionText(action, status, body) {
    var msg = body && body.message ? ' ' + body.message : '';
    if (status === 409) { return 'Not run: the request changed after it was shown. The fresh view is below.' + msg; }
    if (status === 503) { return 'Not run.' + msg; }
    if (status === 200 && !body) {
      return 'Outcome unknown: the queue answered, but its answer could not be read, so the decision may have run. Nothing is retried; the state below is what the queue shows now.';
    }
    if (status !== 200) { return 'Not run: the queue refused the decision (HTTP ' + status + ').' + msg; }
    if (body.outcome === 'exit') {
      if (body.exit === 0) {
        return action === 'allow-once'
          ? 'Allowed once. Allowed is not executed: the use may be spent with no result.'
          : 'Denied.';
      }
      return (EXIT_TEXT[body.exit] || ('yolo exited with code ' + body.exit + '.')) + msg;
    }
    if (body.outcome === 'timeout' || body.outcome === 'signal') {
      return 'Outcome unknown: yolo did not finish cleanly. Nothing is retried; the state below is what yolo reports now.' + msg;
    }
    if (body.outcome === 'start-failed') { return 'Not run: yolo could not be started.' + msg; }
    return 'Outcome unknown: the queue gave an answer it does not recognize.' + msg;
  }

  function finishDecision(action, status, body) {
    if (status === 401) {
      sessionStorage.removeItem(TOKEN_KEY);
      showLinkDead();
      return;
    }
    deciding = false;
    RESULT = status === 0
      ? 'Outcome unknown: the queue did not answer, so it may or may not have run. Nothing is retried; the state below is what the queue shows now.'
      : decisionText(action, status, body);
    if (body && body.view) { render(body.view); }
    lastKey = '';
    if (current) { paint(current); }
  }

  function submitDecision(p, action, note) {
    if (deciding) { return; }
    var token = sessionStorage.getItem(TOKEN_KEY);
    var cur = pendingView(p.id);
    if (!token) { showLinkDead(); return; }
    if (!cur) {
      RESULT = 'Not run: this request is no longer shown as pending.';
      lastKey = '';
      if (current) { paint(current); }
      return;
    }
    var body = { id: p.id, action: action, view_digest: cur.view_digest, nonce: cur.nonce };
    if (note !== undefined) { body.note = note; }
    deciding = true;
    RESULT = 'Sending the decision: wait for the answer.';
    lastKey = '';
    paint(current);
    fetch('/api/decision', {
      method: 'POST',
      headers: { 'Authorization': 'Bearer ' + token, 'Content-Type': 'application/json' },
      body: JSON.stringify(body),
      cache: 'no-store'
    }).then(function (res) {
      var status = res.status;
      return res.text().then(function (t) {
        var parsed = null;
        try { parsed = JSON.parse(t); } catch (e) { parsed = null; }
        finishDecision(action, status, parsed);
      }, function () { finishDecision(action, status, null); });
    }, function () {
      finishDecision(action, 0, null);
    });
  }

  function decisionBox(p) {
    if (p.state !== 'pending' || (p.authority !== 'core' && p.authority !== 'deny-only')) { return null; }
    var box = el('div', 'decide');
    box.appendChild(el('div', 'label', 'Decide here: one click sends one decision, and it is never retried. Timed allow and revoke are not offered here.'));
    if (p.authority === 'core') {
      var allow = el('button', 'decide-allow', 'Allow once');
      allow.type = 'button';
      allow.disabled = deciding;
      allow.addEventListener('click', function () { submitDecision(p, 'allow-once', undefined); });
      box.appendChild(allow);
    }
    var note = el('input');
    note.type = 'text';
    note.maxLength = 500;
    note.placeholder = 'Optional note for Deny';
    box.appendChild(note);
    var deny = el('button', 'decide-deny', 'Deny');
    deny.type = 'button';
    deny.disabled = deciding;
    deny.addEventListener('click', function () {
      var t = note.value.trim();
      submitDecision(p, 'deny', t === '' ? undefined : t);
    });
    box.appendChild(deny);
    return box;
  }

  // requestCard renders one request: a pending one, or (past === true) a history entry's
  // request as last seen. Both take the same masking; a past request's reveal keys are
  // prefixed so a Show on one never reveals the other.
  function requestCard(p, past) {
    if (p.elicitation) { return elicitationCard(p, past); }
    var card = el('section', 'card host-grant');
    var head = el('h3', '', '');
    head.appendChild(el('span', 'tag grant-badge', 'Host Capability Grant'));
    head.appendChild(el('span', '', ' ' + p.headline));
    card.appendChild(head);
    var dl = el('dl');
    row(dl, 'Request', p.id);
    row(dl, past ? 'State when last seen' : 'State', p.state);
    row(dl, 'Source', p.source + (p.source_status ? ' (' + p.source_status + ')' : ''));
    row(dl, 'Authority', p.authority);
    row(dl, 'Jail', p.jail);
    row(dl, 'Workspace', p.workspace);
    if (!past) row(dl, 'Reach', 'A grant from this request is held by the workspace above: every jail of that workspace may use it.');
    row(dl, 'Set', p.set);
    row(dl, 'Repository', p.repo);
    row(dl, 'Action', p.action);
    row(dl, 'Target', p.target);
    row(dl, 'Filed', p.filed);
    row(dl, 'Expires', p.expires);
    row(dl, 'Decided', p.decided);
    if (!past) {
      var rem = row(dl, 'Time left', remainingText(p.remaining_s));
      if (rem) { remainingSpans[p.id] = rem; }
    }
    lines(dl, 'Needs approval for', p.needs_approval);
    row(dl, 'Hook failure', p.hook_failure);
    row(dl, 'Command digest', p.command_digest);
    row(dl, 'Stdin digest', p.stdin_digest);
    row(dl, 'Command (masked)', p.command);
    card.appendChild(dl);
    var db = past ? null : decisionBox(p);
    if (db) { card.appendChild(db); }
    card.appendChild(el('h3', '', 'Arguments, one per line'));
    card.appendChild(argvList((past ? 'h:' : 'p:') + p.id, p.argv));
    var agent = el('div', 'agent');
    agent.appendChild(el('div', 'label', 'Agent-supplied text (written or influenced by the agent; do not trust it)'));
    var adl = el('dl');
    row(adl, 'Title', p.title);
    lines(adl, 'Refs', p.refs);
    agentTextRow(adl, 'Description', p.description);
    agentTextRow(adl, 'Hook output', p.hook_output);
    agent.appendChild(adl);
    card.appendChild(agent);
    return card;
  }

  function table(headers, rows) {
    var t = el('table');
    var tr = el('tr');
    headers.forEach(function (h) { tr.appendChild(el('th', '', h)); });
    t.appendChild(tr);
    rows.forEach(function (r) {
      var x = el('tr');
      r.forEach(function (c) { x.appendChild(el('td', '', c)); });
      t.appendChild(x);
    });
    return t;
  }

  function render(m) {
    current = m;
    lastMessageAt = Date.now();
    var f = m.freshness;
    if (!connected) { connected = true; }
    banner(BANNER_CLASS[f.state] || 'stale', f.message);
    main().classList.remove('grey');
    var key = JSON.stringify(m, function (k, v) {
      return (k === 'now' || k === 'checked_ago_s' || k === 'remaining_s' || k === 'message' || k === 'nonce') ? undefined : v;
    });
    if (key === lastKey) {
      m.pending.forEach(function (p) {
        var s = remainingSpans[p.id];
        if (s) { s.textContent = remainingText(p.remaining_s); }
      });
      return;
    }
    lastKey = key;
    paint(m);
  }

  function paint(m) {
    var root = main();
    root.replaceChildren();
    remainingSpans = {};
    if (RESULT) { root.appendChild(el('p', 'decide-result', RESULT)); }
    var f = m.freshness;
    if (f.state === 'never-loaded') {
      root.appendChild(el('p', 'note', 'Nothing has loaded yet, so there is no list to show. This is not "nothing pending".'));
      return;
    }
    root.appendChild(el('h2', '', 'Pending requests (' + m.pending.length + ')'));
    if (m.pending.length === 0) {
      root.appendChild(el('p', 'note', f.state === 'live'
        ? 'No pending requests.'
        : 'The list is empty, but the state is stale: do not read this as "nothing pending".'));
    }
    m.pending.forEach(function (p) { root.appendChild(requestCard(p, false)); });

    root.appendChild(el('h2', '', 'Live grants (' + m.grants.length + ')'));
    root.appendChild(el('p', 'note', 'A grant belongs to its workspace: every jail of that workspace may use it.'));
    if (m.grants.length > 0) {
      root.appendChild(table(['Grant', 'Source', 'Workspace', 'Jail', 'Set', 'Coverage', 'Uses left', 'Expires', 'Request', 'Used by'],
        m.grants.map(function (g) {
          return [g.id, g.source, g.workspace, g.jail, g.set, g.coverage, String(g.uses_left), g.expires, g.request, g.used_by];
        })));
    }
    root.appendChild(el('h2', '', 'Working set (' + m.working.length + ')'));
    if (m.working.length > 0) {
      root.appendChild(table(['Entry', 'Source', 'Workspace', 'Repository', 'Kind', 'Resource', 'By', 'Added', 'Expires', 'File'],
        m.working.map(function (w) {
          return [w.id, w.source, w.workspace, w.repo, w.kind, w.resource, w.by, w.added, w.expires, w.file];
        })));
    }
    root.appendChild(el('h2', '', 'Sources'));
    if (m.sources.length === 0) {
      root.appendChild(el('p', 'note', 'yolo listed no sources.'));
    } else {
      root.appendChild(table(['Source', 'Status', 'Authority', 'Selection basis'],
        m.sources.map(function (s) { return [s.source, s.status, s.authority, s.selection_basis]; })));
    }
    if (m.diagnostics.length > 0) {
      root.appendChild(el('h2', '', 'Diagnostics'));
      var ul = el('ul');
      m.diagnostics.forEach(function (d) { ul.appendChild(el('li', '', d)); });
      root.appendChild(ul);
    }
    root.appendChild(el('h2', '', 'History since this queue started'));
    root.appendChild(el('p', 'note', m.history.note));
    if (m.history.gaps.length > 0) {
      var gl = el('ul');
      m.history.gaps.forEach(function (g) { gl.appendChild(el('li', '', g)); });
      root.appendChild(gl);
    }
    if (m.history.entries.length === 0) {
      root.appendChild(el('p', 'note', 'Nothing observed yet.'));
    } else {
      root.appendChild(table(['Time', 'Kind', 'Source', 'Workspace', 'Jail', 'What', 'Outcome', 'Id'],
        m.history.entries.map(function (e) { return [e.time, e.kind, e.source, e.workspace, e.jail, e.label, e.outcome, e.key]; })));
      var past = m.history.entries.filter(function (e) { return e.request; });
      if (past.length > 0) {
        root.appendChild(el('h3', '', 'Requests as last seen (' + past.length + ')'));
        root.appendChild(el('p', 'note', 'Each request as this queue last saw it, masked as pending requests are. The outcome is the one in the table above.'));
        past.forEach(function (e) {
          var d = el('details');
          d.open = OPEN[e.key] === true;
          d.addEventListener('toggle', function () {
            if (d.open) { OPEN[e.key] = true; } else { delete OPEN[e.key]; }
          });
          d.appendChild(el('summary', '', e.time + '  ' + e.label + '  ' + e.outcome + '  ' + e.key));
          d.appendChild(requestCard(e.request, true));
          root.appendChild(d);
        });
      }
    }
    if (m.malformed_lines > 0) {
      root.appendChild(el('p', 'note', 'Unreadable watch lines discarded since start: ' + m.malformed_lines));
    }
  }

  function disconnected() {
    connected = false;
    banner('disconnected', 'Disconnected from the queue; reconnecting');
    main().classList.add('grey');
  }

  function sleep(ms) { return new Promise(function (r) { setTimeout(r, ms); }); }

  async function follow(token) {
    var delay = 1000;
    while (!stopped) {
      aborter = new AbortController();
      try {
        var res = await fetch('/api/stream', { headers: { 'Authorization': 'Bearer ' + token }, signal: aborter.signal, cache: 'no-store' });
        if (res.status === 401) {
          sessionStorage.removeItem(TOKEN_KEY);
          showLinkDead();
          return;
        }
        if (!res.ok || !res.body) { throw new Error('stream status ' + res.status); }
        var reader = res.body.getReader();
        var dec = new TextDecoder();
        var buf = '';
        for (;;) {
          var chunk = await reader.read();
          if (chunk.done) { break; }
          buf += dec.decode(chunk.value, { stream: true });
          var at;
          while ((at = buf.indexOf('\n\n')) >= 0) {
            var block = buf.slice(0, at);
            buf = buf.slice(at + 2);
            block.split('\n').forEach(function (l) {
              if (l.indexOf('data: ') === 0) {
                render(JSON.parse(l.slice(6)));
                delay = 1000;
              }
            });
          }
        }
      } catch (e) {
        // fall through to the reconnect below
      }
      if (stopped) { return; }
      disconnected();
      await sleep(delay);
      delay = Math.min(delay * 2, 15000);
    }
  }

  async function start() {
    var hash = location.hash;
    var code = '';
    if (hash.indexOf('#code=') === 0) {
      // Clear the address bar first, whatever the fragment holds.
      var raw = hash.slice(6);
      history.replaceState(null, '', '/');
      try {
        code = decodeURIComponent(raw);
      } catch (e) {
        showLinkDead();
        return;
      }
    }
    if (code) {
      try {
        var res = await fetch('/api/session', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ code: code }),
          cache: 'no-store'
        });
        if (res.status === 200) {
          var body = await res.json();
          sessionStorage.setItem(TOKEN_KEY, body.token);
        } else if (res.status === 409) {
          // The server revoked every session; our own stored token is dead too.
          sessionStorage.removeItem(TOKEN_KEY);
          stopped = true;
          banner('never', LINK_RACE);
          main().replaceChildren();
          return;
        } else {
          showLinkDead();
          return;
        }
      } catch (e) {
        banner('never', 'Could not reach the queue to exchange the link; is it still running?');
        return;
      }
    }
    var token = sessionStorage.getItem(TOKEN_KEY);
    if (!token) { showLinkDead(); return; }
    setInterval(function () {
      if (!stopped && connected && Date.now() - lastMessageAt > 15000) {
        if (aborter) { aborter.abort(); }
      }
    }, 1000);
    follow(token);
  }

  document.addEventListener('visibilitychange', function () {
    if (document.hidden) {
      REVEAL = {};
      if (current) { lastKey = ''; paint(current); }
    }
  });

  start();
})();
