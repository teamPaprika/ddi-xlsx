// Chunked upload, async validation/conversion, and Ncloud Storage commit client.
// All dynamic strings from server responses are inserted via textContent, never innerHTML.
const root = document.getElementById('sub');
const $ = (id) => document.getElementById(id);
const API_BASE = (root.dataset.apiBase || 'api').replace(/\/+$/, '');

let cfg = null;
let transferId = null;
let snapshot = null;
let busy = false;
let pollTimer = null;
let studyIdTouched = false;
let studyIdCodebookKey = null;

function el(tag, attrs = {}, ...children) {
  const node = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs)) {
    if (v === undefined || v === false || v === null) continue;
    if (k.startsWith('on')) node.addEventListener(k.slice(2), v);
    else node.setAttribute(k, v === true ? '' : String(v));
  }
  for (const c of children.flat()) {
    if (c !== undefined && c !== null && c !== false) node.append(c);
  }
  return node;
}

const fmtBytes = (n) => {
  if (n < 1024) return `${n} B`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KiB`;
  return `${(n / 1024 / 1024).toFixed(1)} MiB`;
};

function setStatus(state, text) {
  root.dataset.state = state;
  $('sub-runtime').textContent = text;
}

function setMsg(text, tone) {
  const box = $('sub-msg');
  box.textContent = text;
  if (tone) box.dataset.tone = tone;
  else delete box.dataset.tone;
}

function setJobProgress(visible, pct, text) {
  $('sub-job-progress').hidden = !visible;
  $('sub-job-bar').style.width = `${Math.max(0, Math.min(100, pct || 0))}%`;
  $('sub-job-text').textContent = text || '';
}

async function apiJSON(path, opts = {}) {
  const res = await fetch(`${API_BASE}${path}`, {
    credentials: 'same-origin',
    ...opts,
  });
  const text = await res.text();
  let data = null;
  try { data = text ? JSON.parse(text) : null; } catch { data = { error: text }; }
  if (!res.ok) {
    const err = new Error(data?.error || `요청에 실패했습니다(${res.status}).`);
    err.status = res.status;
    throw err;
  }
  return data;
}

async function ensureTransfer() {
  if (transferId) return transferId;
  const created = await apiJSON('/transfers', { method: 'POST' });
  transferId = created.id;
  snapshot = created;
  return transferId;
}

async function uploadChunked(file, meta, onProgress) {
  const tid = await ensureTransfer();
  const reg = await apiJSON(`/transfers/${tid}/files`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ ...meta, name: file.name, size: file.size }),
  });
  const chunkSize = reg.chunkBytes || cfg?.chunkBytes || 5 * 1024 * 1024;
  const totalChunks = Math.max(1, Math.ceil(file.size / chunkSize));

  for (let i = 0; i < totalChunks; i++) {
    const start = i * chunkSize;
    const end = Math.min(file.size, start + chunkSize);
    const slice = file.slice(start, end);
    const res = await fetch(`${API_BASE}/transfers/${tid}/files/${reg.fileKey}/chunks/${i}`, {
      method: 'PUT',
      credentials: 'same-origin',
      headers: { 'Content-Type': 'application/octet-stream' },
      body: slice,
    });
    if (!res.ok) {
      let msg = `조각 업로드에 실패했습니다(${res.status}).`;
      try { msg = (await res.json()).error || msg; } catch {}
      throw new Error(msg);
    }
    if (onProgress) onProgress(Math.round(((i + 1) / totalChunks) * 100), i + 1, totalChunks);
  }

  const snap = await apiJSON(`/transfers/${tid}/files/${reg.fileKey}/complete`, { method: 'POST' });
  snapshot = snap;
  return snap;
}

function filesByRole(role, fileId) {
  if (!snapshot?.files) return [];
  return snapshot.files.filter((f) => f.complete && f.role === role && (!fileId || f.fileId === fileId));
}

function renderCodebookSection() {
  const cbFiles = filesByRole('codebook');
  const cbFile = cbFiles[cbFiles.length - 1];
  const infoBox = $('sub-cb-info');
  const studyWrap = $('sub-study-id-wrap');
  const studyInput = $('sub-study-id');
  if (!cbFile) {
    infoBox.hidden = true;
    studyWrap.hidden = true;
    studyIdCodebookKey = null;
    studyIdTouched = false;
    studyInput.value = '';
    return;
  }
  const cbKey = cbFile.key ?? `${cbFile.originalName}:${cbFile.receivedBytes}`;
  if (cbKey !== studyIdCodebookKey) {
    studyIdCodebookKey = cbKey;
    studyIdTouched = false;
    studyInput.value = snapshot.codebook?.studyId || '';
  }
  infoBox.hidden = false;
  studyWrap.hidden = false;
  $('sub-cb-name').textContent = `${cbFile.originalName} (${fmtBytes(cbFile.receivedBytes)})`;
  if (snapshot.codebook) {
    const cb = snapshot.codebook;
    $('sub-cb-meta').textContent = `조사 ID: ${cb.studyId || '-'} · 양식 버전: v${cb.templateVersion || '-'} · 파일 슬롯 ${cb.files?.length || 0}개`;
    if (!studyIdTouched && cb.studyId) {
      studyInput.value = cb.studyId;
    }
  } else {
    $('sub-cb-meta').textContent = '코드북이 올라갔습니다. 변환·검사를 실행하면 상세 결과를 확인합니다.';
  }
}

function renderDataSlots() {
  const container = $('sub-data-slots');
  const emptyHint = $('sub-data-empty');
  const cbFiles = snapshot?.codebook?.files;
  if (!cbFiles || cbFiles.length === 0) {
    emptyHint.hidden = false;
    container.replaceChildren();
    return;
  }
  emptyHint.hidden = true;
  container.replaceChildren(...cbFiles.map((spec) => buildDataSlotCard(spec)));
}

function buildDataSlotCard(spec) {
  const fid = spec.fileId;
  const tabFile = filesByRole('data', fid)[0];
  const wideFile = filesByRole('data_wide', fid)[0];
  const longFile = filesByRole('data_long', fid)[0];
  let mode = (wideFile || longFile) && !tabFile ? 'parquet' : 'tabular';

  const card = el('div', { class: 'sub-slot' });
  const progBox = el('div', { class: 'sub-progress', hidden: true });
  const progBar = el('span');
  const progText = el('small');
  progBox.append(el('div', { class: 'sub-progress-bar' }, progBar), progText);

  const targetInput = el('input', {
    type: 'text',
    value: tabFile?.target || wideFile?.target || spec.target || '',
    placeholder: '예: 학생, 교사',
  });
  const keyInput = el('input', {
    type: 'text',
    value: tabFile?.responseIdCol || (spec.keyVars?.[0] || ''),
    placeholder: spec.keyVars?.length ? `기본: ${spec.keyVars.join('+')}` : '비우면 자동 감지',
  });

  const body = el('div');

  const drawBody = () => {
    body.replaceChildren();
    if (mode === 'tabular') {
      const fileIn = el('input', {
        type: 'file',
        accept: '.csv,.xlsx',
        onchange: async (e) => {
          const f = e.target.files[0];
          e.target.value = '';
          if (!f) return;
          await runFileUpload(f, {
            role: 'data',
            fileId: fid,
            target: targetInput.value.trim(),
            responseIdCol: keyInput.value.trim(),
          }, progBox, progBar, progText);
        },
      });
      body.append(
        el('div', { class: 'sub-field-row' },
          el('label', { class: 'sub-field' }, el('span', { class: 'pg-label' }, '대상 표기 (선택)'), targetInput),
          el('label', { class: 'sub-field' }, el('span', { class: 'pg-label' }, 'response_id 열 (선택)'), keyInput),
        ),
        el('div', { class: 'sub-file-input' }, fileIn),
      );
      if (tabFile) body.append(uploadedChip(tabFile, 'CSV/Excel 원본'));
    } else {
      const wideIn = el('input', {
        type: 'file',
        accept: '.parquet',
        onchange: async (e) => {
          const f = e.target.files[0];
          e.target.value = '';
          if (!f) return;
          await runFileUpload(f, { role: 'data_wide', fileId: fid, target: targetInput.value.trim() }, progBox, progBar, progText);
        },
      });
      const longIn = el('input', {
        type: 'file',
        accept: '.parquet',
        onchange: async (e) => {
          const f = e.target.files[0];
          e.target.value = '';
          if (!f) return;
          await runFileUpload(f, { role: 'data_long', fileId: fid, target: targetInput.value.trim() }, progBox, progBar, progText);
        },
      });
      body.append(
        el('label', { class: 'sub-field' }, el('span', { class: 'pg-label' }, '대상 표기 (선택)'), targetInput),
        el('div', { class: 'sub-file-input' }, el('span', { class: 'pg-label' }, 'Wide Parquet'), wideIn),
        wideFile && uploadedChip(wideFile, 'Wide Parquet'),
        el('div', { class: 'sub-file-input' }, el('span', { class: 'pg-label' }, 'Long Parquet'), longIn),
        longFile && uploadedChip(longFile, 'Long Parquet'),
      );
    }
  };

  const modeName = `sub-mode-${fid}`;
  const modeRow = el('div', { class: 'sub-mode-row' },
    el('label', {},
      el('input', {
        type: 'radio', name: modeName, value: 'tabular', checked: mode === 'tabular',
        onchange: () => { mode = 'tabular'; drawBody(); },
      }), 'CSV·Excel 원본 (Parquet 자동 변환)'),
    el('label', {},
      el('input', {
        type: 'radio', name: modeName, value: 'parquet', checked: mode === 'parquet',
        onchange: () => { mode = 'parquet'; drawBody(); },
      }), '준비된 Parquet 첨부'),
  );

  const expectedMeta = [
    spec.target && `대상 ${spec.target}`,
    spec.expectedRows ? `기대 사례 ${spec.expectedRows.toLocaleString()}행` : null,
    spec.expectedCols ? `변수 ${spec.expectedCols}개` : null,
  ].filter(Boolean).join(' · ');

  card.append(
    el('div', { class: 'sub-slot-head' },
      el('b', {}, `${fid}${spec.name && spec.name !== fid ? ` · ${spec.name}` : ''}`),
      expectedMeta && el('span', { class: 'sub-slot-meta' }, expectedMeta),
    ),
    modeRow,
    body,
    progBox,
  );
  drawBody();
  return card;
}

function uploadedChip(f, badge) {
  return el('div', { class: 'sub-uploaded-chip' },
    el('span', {}, `[${badge}] ${f.originalName} (${fmtBytes(f.receivedBytes)})`),
    el('button', {
      type: 'button',
      class: 'pg-btn pg-quiet',
      onclick: async () => {
        if (busy) return;
        snapshot = await apiJSON(`/transfers/${transferId}/files/${f.key}`, { method: 'DELETE' });
        renderAll();
      },
    }, '삭제'),
  );
}

function renderDocList() {
  const list = $('sub-doc-list');
  const docs = filesByRole('doc');
  list.replaceChildren(...docs.map((d) => {
    const label = [d.docType, d.target, d.source].filter(Boolean).join(' · ');
    return uploadedChip(d, label || 'DOC');
  }));
}

function renderValidationResult() {
  const out = $('sub-validation-result');
  out.replaceChildren();
  if (!snapshot || (snapshot.state !== 'validated' && snapshot.state !== 'committed' && snapshot.state !== 'committing')) {
    return;
  }

  out.append(el('div', { class: 'pg-summary' },
    el('span', { class: 'pg-stat', 'data-tone': snapshot.rejections ? 'bad' : 'ok' }, `반려 ${snapshot.rejections}`),
    el('span', { class: 'pg-stat', 'data-tone': snapshot.warnings ? 'warn' : 'ok' }, `경고 ${snapshot.warnings}`),
    snapshot.reports > 0 && el('span', { class: 'pg-stat' }, `보고 ${snapshot.reports}`),
  ));

  if (snapshot.dataResults?.length) {
    out.append(el('div', { class: 'pg-section' },
      el('span', { class: 'pg-label' }, '응답데이터 변환·검증 요약'),
      el('ul', { class: 'pg-steps' }, snapshot.dataResults.map((r) => el('li', {},
        el('div', {},
          el('b', {}, `${r.fileId}`),
          el('small', {}, `Wide ${r.wideRows.toLocaleString()}행 × ${r.wideCols}열 · Long ${r.longRows.toLocaleString()}행${r.responseIdCol ? ` · response_id: ${r.responseIdCol}` : ''}`),
        ),
        el('span', { class: 'pg-stat', 'data-tone': 'ok' }, '준비됨'),
      ))),
    ));
  }

  if (snapshot.issues?.length) {
    out.append(buildIssueList(snapshot.issues));
  }
}

function buildIssueList(issues) {
  const list = el('div', { class: 'pg-issues' });
  const level = el('select', { 'aria-label': '발견 항목 수준' },
    el('option', { value: 'all' }, '전체'),
    el('option', { value: 'R' }, '반려'),
    el('option', { value: 'W' }, '경고'),
    el('option', { value: 'I' }, '보고'),
  );
  const search = el('input', { type: 'search', placeholder: '규칙, 파일, 변수, 메시지 검색', 'aria-label': '발견 항목 검색' });
  const count = el('span', { class: 'pg-label' });
  const draw = () => {
    const q = search.value.trim().toLowerCase();
    const shown = issues.filter((i) => (level.value === 'all' || i.Level === level.value) &&
      Object.values(i).join(' ').toLowerCase().includes(q));
    count.textContent = `발견 항목 ${shown.length} / ${issues.length}`;
    list.replaceChildren(...(shown.length ? shown.map((iss) => {
      const loc = iss.Sheet ? iss.Sheet + (iss.Cell ? `!${iss.Cell}` : '') : iss.Path || iss.FileNo || '문서 전체';
      return el('article', { class: 'pg-issue' },
        el('div', { class: 'pg-issue-head' },
          el('span', { class: 'pg-stat', 'data-tone': iss.Level === 'R' ? 'bad' : 'warn' }, ({ R: '반려', W: '경고', I: '보고' })[iss.Level] || iss.Level),
          el('b', {}, iss.Rule),
          el('code', {}, loc),
        ),
        el('p', {}, iss.Message),
        (iss.Actual || iss.Expected) && el('dl', {},
          iss.Actual && [el('dt', {}, '읽은 값'), el('dd', {}, iss.Actual)],
          iss.Expected && [el('dt', {}, '기대값'), el('dd', {}, iss.Expected)],
        ),
      );
    }) : [el('p', { class: 'pg-empty' }, '조건에 맞는 항목이 없습니다.')]));
  };
  level.addEventListener('change', draw);
  search.addEventListener('input', draw);
  draw();
  return el('div', { class: 'pg-section' }, count, el('div', { class: 'pg-filter' }, level, search), list);
}

function renderCommitResult() {
  const out = $('sub-commit-result');
  out.replaceChildren();
  if (!snapshot?.manifest) return;

  const m = snapshot.manifest;
  const rows = m.files.map((f) => el('tr', {},
    el('td', {}, el('code', {}, f.path)),
    el('td', {}, f.kind),
    el('td', {}, fmtBytes(f.size)),
    el('td', {}, el('code', {}, f.md5)),
  ));

  out.append(el('div', { class: 'sub-receipt' },
    el('h3', {}, 'Ncloud Storage 전송이 완료되었습니다'),
    el('p', {}, '전송 ID: ', el('code', {}, m.transferId)),
    el('p', {}, '업로드 경로: ', el('code', {}, snapshot.s3Prefix || '')),
    m.forced && el('p', {}, `강제 전송 사유: ${m.forceReason}`),
    el('div', { class: 'pg-actions', style: 'margin-top:0.5rem' },
      el('a', {
        class: 'pg-btn',
        href: `${API_BASE}/transfers/${transferId}/manifest`,
        download: `${m.studyId}_${m.transferId}_MANIFEST.json`,
      }, '_MANIFEST.json 영수증 받기'),
    ),
    el('div', { class: 'sub-table-wrap' },
      el('table', { class: 'sub-receipt-table' },
        el('thead', {}, el('tr', {}, el('th', {}, '경로'), el('th', {}, '종류'), el('th', {}, '크기'), el('th', {}, 'MD5'))),
        el('tbody', {}, rows),
      ),
    ),
  ));
}

function updateControls() {
  const ready = Boolean(cfg?.authenticated && cfg?.serverMode);
  const hasCodebook = filesByRole('codebook').length > 0;
  const inJob = snapshot && (snapshot.state === 'validating' || snapshot.state === 'committing');
  $('sub-validate').disabled = !ready || busy || inJob || !hasCodebook;

  const showForce = Boolean(snapshot?.canForceCommit && cfg?.allowForceUpload);
  $('sub-force-box').hidden = !showForce;
  const forceChecked = showForce && $('sub-force-toggle').checked && $('sub-force-reason').value.trim().length > 0;

  const canSend = Boolean(ready && cfg?.uploadConfigured && !busy && !inJob && (snapshot?.canCommit || forceChecked));
  $('sub-commit').disabled = !canSend;
}

function renderAll() {
  renderCodebookSection();
  renderDataSlots();
  renderDocList();
  renderValidationResult();
  renderCommitResult();
  updateControls();
}

async function runFileUpload(file, meta, progBox, progBar, progText) {
  if (busy) return;
  busy = true;
  setStatus('busy', `${file.name} 업로드 중입니다.`);
  progBox.hidden = false;
  progBar.style.width = '0%';
  progText.textContent = `${file.name} 준비 중...`;
  updateControls();
  try {
    await uploadChunked(file, meta, (pct, cur, total) => {
      progBar.style.width = `${pct}%`;
      progText.textContent = `${file.name} 업로드 중 (${cur}/${total} 조각 · ${pct}%)`;
    });
    progText.textContent = `${file.name} 업로드 완료`;
    setStatus('ready', '준비 완료');
    setMsg(`${file.name}을 올렸습니다. 모든 파일이 준비되면 변환·검사를 실행하세요.`);
    renderAll();
  } catch (err) {
    setStatus('error', '업로드 실패');
    setMsg(err.message, 'bad');
  } finally {
    busy = false;
    updateControls();
  }
}

function startPolling() {
  stopPolling();
  pollTimer = setInterval(async () => {
    if (!transferId) return;
    try {
      const snap = await apiJSON(`/transfers/${transferId}`);
      snapshot = snap;
      setJobProgress(true, snap.progress, snap.stage);
      if (snap.state === 'validated') {
        stopPolling();
        setJobProgress(false);
        setStatus('ready', '검사 완료');
        setMsg(snap.stage, snap.rejections ? 'bad' : snap.warnings ? 'warn' : 'ok');
        renderAll();
      } else if (snap.state === 'committed') {
        stopPolling();
        setJobProgress(false);
        setStatus('ready', '전송 완료');
        setMsg(snap.stage, 'ok');
        renderAll();
      } else if (snap.state === 'failed') {
        stopPolling();
        setJobProgress(false);
        setStatus('error', '작업 실패');
        setMsg(snap.error || '작업 중 오류가 발생했습니다.', 'bad');
        renderAll();
      } else {
        updateControls();
      }
    } catch (err) {
      stopPolling();
      setStatus('error', '상태 조회 실패');
      setMsg(err.message, 'bad');
    }
  }, 500);
}

function stopPolling() {
  if (pollTimer) {
    clearInterval(pollTimer);
    pollTimer = null;
  }
}

async function init() {
  try {
    cfg = await apiJSON('/config');
  } catch {
    setStatus('error', '정적 문서 모드');
    $('sub-offline-banner').hidden = false;
    $('sub-workspace').hidden = true;
    return;
  }

  const envBadge = $('sub-env');
  envBadge.hidden = false;
  envBadge.dataset.env = cfg.targetEnv || 'dev';
  envBadge.textContent = `${cfg.targetEnvLabel || cfg.targetEnv}${cfg.bucket ? ` · ${cfg.bucket}` : ''}`;

  if (cfg.user) {
    $('sub-user').hidden = false;
    $('sub-user').textContent = cfg.user;
  }

  if (!cfg.authenticated) {
    setStatus('error', '로그인 필요');
    $('sub-auth-banner').hidden = false;
    if (cfg.loginUrl) {
      $('sub-login-link').href = cfg.loginUrl;
      $('sub-login-link').hidden = false;
    }
    $('sub-workspace').hidden = true;
    return;
  }

  setStatus('ready', cfg.uploadConfigured ? '서버 준비 완료' : '변환·검사 전용 (Ncloud 미설정)');
  if (!cfg.uploadConfigured) {
    setMsg('S3 업로드 환경변수가 아직 설정되지 않아 변환·검사까지만 실행할 수 있습니다.', 'warn');
  }
  updateControls();
}

// Event wiring.
$('sub-cb-file').addEventListener('change', async (e) => {
  const f = e.target.files[0];
  e.target.value = '';
  if (!f) return;
  await runFileUpload(f, { role: 'codebook' }, $('sub-cb-progress'), $('sub-cb-bar'), $('sub-cb-progress-text'));
});

const cbDrop = $('sub-cb-drop');
cbDrop.addEventListener('dragover', (e) => { e.preventDefault(); cbDrop.dataset.over = 'true'; });
cbDrop.addEventListener('dragleave', () => { delete cbDrop.dataset.over; });
cbDrop.addEventListener('drop', async (e) => {
  e.preventDefault();
  delete cbDrop.dataset.over;
  const f = e.dataTransfer.files[0];
  if (f) await runFileUpload(f, { role: 'codebook' }, $('sub-cb-progress'), $('sub-cb-bar'), $('sub-cb-progress-text'));
});

$('sub-doc-add').addEventListener('click', async () => {
  const inputEl = $('sub-doc-file');
  const f = inputEl.files[0];
  if (!f) {
    setMsg('추가할 부속문서 파일을 먼저 선택하세요.', 'warn');
    return;
  }
  const docType = $('sub-doc-type').value;
  const target = $('sub-doc-target').value.trim();
  const source = $('sub-doc-source').value.trim();
  inputEl.value = '';
  await runFileUpload(f, { role: 'doc', docType, target, source }, $('sub-doc-progress'), $('sub-doc-bar'), $('sub-doc-progress-text'));
});

$('sub-study-id').addEventListener('input', () => {
  studyIdTouched = true;
});

$('sub-validate').addEventListener('click', async () => {
  if (!transferId || busy) return;
  try {
    setStatus('busy', '변환·검사 실행 중입니다.');
    setJobProgress(true, 5, '서버에서 코드북과 응답데이터를 처리하는 중입니다.');
    const studyIdOverride = $('sub-study-id').value.trim();
    snapshot = await apiJSON(`/transfers/${transferId}/validate`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ studyIdOverride }),
    });
    updateControls();
    startPolling();
  } catch (err) {
    setJobProgress(false);
    setStatus('error', '변환·검사 실패');
    setMsg(err.message, 'bad');
  }
});

$('sub-commit').addEventListener('click', async () => {
  if (!transferId || busy) return;
  const force = Boolean(snapshot?.canForceCommit && $('sub-force-toggle').checked);
  const forceReason = $('sub-force-reason').value.trim();
  try {
    setStatus('busy', 'Ncloud Storage로 전송 중입니다.');
    setJobProgress(true, 5, '해시 계산 및 업로드를 시작합니다.');
    snapshot = await apiJSON(`/transfers/${transferId}/commit`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ force, forceReason }),
    });
    updateControls();
    startPolling();
  } catch (err) {
    setJobProgress(false);
    setStatus('error', '전송 실패');
    setMsg(err.message, 'bad');
  }
});

$('sub-force-toggle').addEventListener('change', updateControls);
$('sub-force-reason').addEventListener('input', updateControls);

$('sub-reset').addEventListener('click', () => {
  stopPolling();
  transferId = null;
  snapshot = null;
  studyIdTouched = false;
  studyIdCodebookKey = null;
  $('sub-study-id').value = '';
  $('sub-study-id-wrap').hidden = true;
  $('sub-force-toggle').checked = false;
  $('sub-force-reason').value = '';
  $('sub-cb-progress').hidden = true;
  $('sub-doc-progress').hidden = true;
  setJobProgress(false);
  setMsg('새 제출을 시작합니다. 코드북 파일을 올려 주세요.');
  setStatus('ready', '서버 준비 완료');
  renderAll();
});

init();
