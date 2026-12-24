import assert from 'node:assert/strict';
import test from 'node:test';

class FakeElement {
  constructor(tag, id = '') {
    this.tagName = tag.toUpperCase();
    this.id = id;
    this.hidden = false;
    this.disabled = false;
    this.checked = false;
    this.value = '';
    this.textContent = '';
    this.href = '';
    this.dataset = {};
    this.style = {};
    this.children = [];
    this.files = [];
    this._listeners = new Map();
  }

  addEventListener(type, fn) {
    if (!this._listeners.has(type)) this._listeners.set(type, []);
    this._listeners.get(type).push(fn);
  }

  async dispatch(type, event = {}) {
    const ev = { target: this, preventDefault() {}, ...event };
    for (const fn of this._listeners.get(type) || []) {
      await fn(ev);
    }
  }

  setAttribute(k, v) {
    if (k === 'id') this.id = v;
    else if (k.startsWith('data-')) {
      const key = k.slice(5).replace(/-([a-z])/g, (_, c) => c.toUpperCase());
      this.dataset[key] = v;
    } else if (k === 'hidden') {
      this.hidden = true;
    } else if (k === 'disabled') {
      this.disabled = true;
    } else if (k === 'checked') {
      this.checked = true;
    } else {
      this[k] = v;
    }
  }

  append(...nodes) {
    this.children.push(...nodes);
  }

  replaceChildren(...nodes) {
    this.children = [...nodes];
  }
}

function makeFakeDOM() {
  const byId = new Map();
  const make = (id, tag = 'div') => {
    const el = new FakeElement(tag, id);
    byId.set(id, el);
    return el;
  };

  const root = make('sub');
  root.dataset.apiBase = 'api';

  [
    ['sub-runtime', 'span'],
    ['sub-env', 'span'],
    ['sub-user', 'span'],
    ['sub-auth-banner', 'div'],
    ['sub-login-link', 'a'],
    ['sub-offline-banner', 'div'],
    ['sub-workspace', 'div'],
    ['sub-cb-drop', 'label'],
    ['sub-cb-file', 'input'],
    ['sub-cb-progress', 'div'],
    ['sub-cb-bar', 'span'],
    ['sub-cb-progress-text', 'small'],
    ['sub-cb-info', 'div'],
    ['sub-cb-name', 'b'],
    ['sub-cb-meta', 'small'],
    ['sub-study-id-wrap', 'label'],
    ['sub-study-id', 'input'],
    ['sub-data-empty', 'p'],
    ['sub-data-slots', 'div'],
    ['sub-doc-type', 'select'],
    ['sub-doc-target', 'input'],
    ['sub-doc-source', 'input'],
    ['sub-doc-file', 'input'],
    ['sub-doc-add', 'button'],
    ['sub-doc-progress', 'div'],
    ['sub-doc-bar', 'span'],
    ['sub-doc-progress-text', 'small'],
    ['sub-doc-list', 'div'],
    ['sub-validate', 'button'],
    ['sub-job-progress', 'div'],
    ['sub-job-bar', 'span'],
    ['sub-job-text', 'small'],
    ['sub-msg', 'div'],
    ['sub-validation-result', 'div'],
    ['sub-force-box', 'div'],
    ['sub-force-toggle', 'input'],
    ['sub-force-reason', 'input'],
    ['sub-commit', 'button'],
    ['sub-commit-result', 'div'],
    ['sub-reset', 'button'],
  ].forEach(([id, tag]) => make(id, tag));

  const document = {
    getElementById: (id) => {
      if (!byId.has(id)) throw new Error(`missing fake element: #${id}`);
      return byId.get(id);
    },
    createElement: (tag) => new FakeElement(tag),
  };

  return { document, $: (id) => document.getElementById(id) };
}

function jsonResponse(body, status = 200) {
  return {
    ok: status >= 200 && status < 300,
    status,
    async text() { return JSON.stringify(body); },
    async json() { return body; },
  };
}

function makeFile(name, content) {
  const buf = Buffer.from(content);
  return {
    name,
    size: buf.length,
    slice: (start, end) => buf.subarray(start, end),
  };
}

async function flush() {
  for (let i = 0; i < 5; i++) {
    await new Promise((resolve) => setImmediate(resolve));
  }
}

test('codebook replacement resets studyId override state and keeps edits for the same codebook', async () => {
  const { document, $ } = makeFakeDOM();
  const prevDocument = globalThis.document;
  const prevFetch = globalThis.fetch;

  const validatePayloads = [];
  let registered = null;
  let currentFile = null;
  let currentCodebook = null;
  const fileQueue = [
    { key: 'cb-a', originalName: 'A.xml', codebook: { studyId: 'A-2025', templateVersion: '4.2.3', files: [] } },
    { key: 'cb-b', originalName: 'B.xml', codebook: { studyId: 'B-2025', templateVersion: '4.2.3', files: [] } },
    { key: 'cb-c', originalName: 'C.xml', codebook: null },
  ];

  const snapshot = (state = 'uploading') => ({
    id: 'tr-1',
    state,
    stage: state === 'validated' ? '검사 완료' : '준비 완료',
    progress: state === 'validated' ? 100 : 0,
    files: currentFile ? [currentFile] : [],
    codebook: currentCodebook,
    issues: [],
    rejections: 0,
    warnings: 0,
    reports: 0,
    canCommit: state === 'validated',
    canForceCommit: false,
  });

  globalThis.document = document;
  globalThis.fetch = async (url, opts = {}) => {
    const method = opts.method || 'GET';
    if (url === 'api/config') {
      return jsonResponse({
        authenticated: true,
        serverMode: true,
        uploadConfigured: true,
        allowForceUpload: false,
        targetEnv: 'dev',
        targetEnvLabel: '개발',
        chunkBytes: 1024,
      });
    }
    if (url === 'api/transfers' && method === 'POST') {
      return jsonResponse(snapshot('uploading'), 201);
    }
    if (url === 'api/transfers/tr-1/files' && method === 'POST') {
      registered = fileQueue.shift();
      return jsonResponse({ fileKey: registered.key, chunkBytes: 1024 }, 201);
    }
    if (url.startsWith('api/transfers/tr-1/files/') && url.includes('/chunks/') && method === 'PUT') {
      return jsonResponse({ index: 0, bytes: opts.body.length });
    }
    if (url.startsWith('api/transfers/tr-1/files/') && url.endsWith('/complete') && method === 'POST') {
      currentFile = {
        key: registered.key,
        role: 'codebook',
        originalName: registered.originalName,
        receivedBytes: 12,
        complete: true,
      };
      currentCodebook = registered.codebook;
      return jsonResponse(snapshot('uploading'));
    }
    if (url === 'api/transfers/tr-1/validate' && method === 'POST') {
      const payload = JSON.parse(opts.body);
      validatePayloads.push(payload);
      return jsonResponse(snapshot('validated'), 202);
    }
    if (url === 'api/transfers/tr-1' && method === 'GET') {
      return jsonResponse(snapshot('validated'));
    }
    throw new Error(`unexpected fetch: ${method} ${url}`);
  };

  try {
    await import('../server-static/submit/app.js');
    await flush();

    const uploadCodebook = async (name) => {
      const cbInput = $('sub-cb-file');
      cbInput.files = [makeFile(name, '<codeBook/>')];
      await cbInput.dispatch('change');
      await flush();
    };

    // 1. Upload codebook A -> studyId auto-filled with A-2025.
    await uploadCodebook('A.xml');
    assert.equal($('sub-study-id').value, 'A-2025');
    assert.match($('sub-cb-meta').textContent, /A-2025/);

    // 2. User edits studyId to A-CUSTOM.
    $('sub-study-id').value = 'A-CUSTOM';
    await $('sub-study-id').dispatch('input');

    // 3. Replace with codebook B -> metadata and input must both reset to B-2025.
    await uploadCodebook('B.xml');
    assert.match($('sub-cb-meta').textContent, /B-2025/);
    assert.equal($('sub-study-id').value, 'B-2025');

    // 4. Validate -> sends B-2025, not A-CUSTOM.
    await $('sub-validate').dispatch('click');
    await flush();
    assert.deepEqual(validatePayloads.at(-1), { studyIdOverride: 'B-2025' });

    // 5. Edit B's studyId, then replace with codebook C (no metadata) -> input clears to ''.
    $('sub-study-id').value = 'B-CUSTOM';
    await $('sub-study-id').dispatch('input');
    await uploadCodebook('C.xml');
    assert.equal($('sub-study-id').value, '');
    await $('sub-validate').dispatch('click');
    await flush();
    assert.deepEqual(validatePayloads.at(-1), { studyIdOverride: '' });

    // 6. Edit studyId for the same codebook C and receive a validated poll snapshot with cb-c -> keeps C-CUSTOM.
    $('sub-study-id').value = 'C-CUSTOM';
    await $('sub-study-id').dispatch('input');
    currentCodebook = { studyId: 'C-2025', templateVersion: '4.2.3', files: [] };
    await $('sub-validate').dispatch('click');
    await new Promise((resolve) => setTimeout(resolve, 600));
    assert.equal($('sub-study-id').value, 'C-CUSTOM');
    assert.deepEqual(validatePayloads.at(-1), { studyIdOverride: 'C-CUSTOM' });

    // Clean up any open interval timer.
    await $('sub-reset').dispatch('click');
  } finally {
    globalThis.document = prevDocument;
    globalThis.fetch = prevFetch;
  }
});
