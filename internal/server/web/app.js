(() => {
  'use strict';

  const PALETTE = ['#3b82f6', '#10b981', '#f59e0b', '#8b5cf6', '#ec4899', '#06b6d4', '#f97316'];
  const LS_TOKEN = 'agy_stats_token';
  const LS_THEME = 'agy_stats_theme';

  const state = {
    token: localStorage.getItem(LS_TOKEN) || '',
    authRequired: false,
    activeTab: 'overview',
    window: 'today',
    customStart: '',
    customEnd: '',
    ovDevice: '',
    ovModel: '',
    chartMetric: 'tokens',
    deviceSort: { col: 'total_tokens', desc: true },
    modelSort: { col: 'total_tokens', desc: true },

    reqDevice: '',
    reqModel: '',
    reqStatus: '0',
    reqSearch: '',
    reqSort: { col: 'time', desc: true },
    reqPage: 1,
    reqPageSize: 50,
    selectedReqId: '',

    refreshMs: 30000,
    tpsMode: 'weighted',
    includeSubagent: true,
    includeInterrupted: false,
    refreshTimer: null,

    lastOverview: null,
    lastRequests: null,
  };

  const $ = (sel) => document.querySelector(sel);
  const $$ = (sel) => Array.from(document.querySelectorAll(sel));

  function esc(s) {
    return String(s == null ? '' : s)
      .replace(/&/g, '&amp;')
      .replace(/</g, '&lt;')
      .replace(/>/g, '&gt;')
      .replace(/"/g, '&quot;')
      .replace(/'/g, '&#39;');
  }

  function fmtTokens(n) {
    n = Number(n) || 0;
    if (n >= 1e9) return (n / 1e9).toFixed(2) + 'B';
    if (n >= 1e6) return (n / 1e6).toFixed(2) + 'M';
    if (n >= 1e4) return (n / 1e3).toFixed(1) + 'k';
    if (n >= 1e3) return (n / 1e3).toFixed(2) + 'k';
    return String(Math.round(n));
  }

  function fmtInt(n) {
    return (Number(n) || 0).toLocaleString('en-US');
  }

  function fmtPct(r, ok) {
    if (!ok) return '--';
    return (r * 100).toFixed(1) + '%';
  }

  function fmtDur(ms, ok) {
    if (!ok || ms <= 0) return '--';
    if (ms < 1000) return Math.round(ms) + 'ms';
    if (ms < 60000) return (ms / 1000).toFixed(2) + 's';
    const m = Math.floor(ms / 60000);
    const s = ((ms % 60000) / 1000).toFixed(1);
    return `${m}m${s}s`;
  }

  function fmtTPS(v, ok) {
    if (!ok || v <= 0) return '--';
    return v.toFixed(1) + '/s';
  }

  function fmtUSD(v, ok) {
    if (!ok) return '--';
    if (v === 0) return '$0.00';
    if (v < 0.01) return '$' + v.toFixed(4);
    if (v < 1) return '$' + v.toFixed(3);
    return '$' + v.toFixed(2);
  }

  function fmtTimeShort(ms) {
    if (!ms) return '--';
    const d = new Date(ms);
    const pad = (x) => String(x).padStart(2, '0');
    return `${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`;
  }

  function fmtTimeFull(ms) {
    if (!ms) return '--';
    const d = new Date(ms);
    const pad = (x, l = 2) => String(x).padStart(l, '0');
    return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}.${pad(d.getMilliseconds(), 3)}`;
  }

  function cacheCls(r, ok) {
    if (!ok) return 'muted';
    if (r >= 0.8) return 'c-success';
    if (r >= 0.5) return 'c-warning';
    return 'c-danger';
  }

  function ttftCls(ms, ok) {
    if (!ok || ms <= 0) return 'muted';
    if (ms >= 8000) return 'c-danger';
    if (ms >= 4000) return 'c-warning';
    return 'c-success';
  }

  function durCls(ms, ok) {
    if (!ok || ms <= 0) return 'muted';
    if (ms >= 30000) return 'c-danger';
    if (ms >= 10000) return 'c-warning';
    return 'c-success';
  }

  function tpsCls(v, ok) {
    if (!ok || v <= 0) return 'muted';
    if (v >= 100) return 'c-success';
    if (v >= 40) return 'c-warning';
    return 'c-danger';
  }

  function statusCls(st) {
    if (st === 2) return 'c-danger';
    if (st === 1) return 'c-warning';
    return 'c-success';
  }

  function applyTheme(mode) {
    if (mode === 'dark' || mode === 'light') {
      document.documentElement.setAttribute('data-theme', mode);
      localStorage.setItem(LS_THEME, mode);
    } else {
      const dark = window.matchMedia && window.matchMedia('(prefers-color-scheme: dark)').matches;
      document.documentElement.setAttribute('data-theme', dark ? 'dark' : 'light');
    }
  }

  async function apiFetch(path) {
    const headers = {};
    if (state.token) {
      headers['Authorization'] = 'Bearer ' + state.token;
    }
    const resp = await fetch(path, { headers });
    if (resp.status === 401) {
      showAuthGate('访问密钥无效或已过期，请重新输入');
      throw new Error('unauthorized');
    }
    if (!resp.ok) {
      let msg = `HTTP ${resp.status}`;
      try {
        const j = await resp.json();
        if (j && j.error) msg = j.error;
      } catch (_) {}
      throw new Error(msg);
    }
    return resp;
  }

  function showAuthGate(errMsg) {
    stopAutoRefresh();
    $('#app-shell').classList.add('hidden');
    $('#auth-gate').classList.remove('hidden');
    const errEl = $('#auth-error');
    if (errMsg) {
      errEl.textContent = errMsg;
      errEl.classList.remove('hidden');
    } else {
      errEl.classList.add('hidden');
    }
    $('#auth-token-input').focus();
  }

  function showAppShell() {
    $('#auth-gate').classList.add('hidden');
    $('#app-shell').classList.remove('hidden');
    if (state.authRequired) {
      $('#set-auth-section').classList.remove('hidden');
    }
  }

  function populateSelect(el, items, currentValue, allLabel) {
    const html = [`<option value="">${esc(allLabel)}</option>`];
    let found = currentValue === '';
    for (const it of items) {
      if (it.value === currentValue) found = true;
      html.push(`<option value="${esc(it.value)}">${esc(it.label)}</option>`);
    }
    el.innerHTML = html.join('');
    el.value = found ? currentValue : '';
    return el.value;
  }

  async function loadOverview() {
    const p = new URLSearchParams();
    p.set('window', state.window);
    if (state.window === 'custom') {
      if (state.customStart) p.set('start', String(new Date(state.customStart).getTime()));
      if (state.customEnd) p.set('end', String(new Date(state.customEnd).getTime()));
    }
    if (state.ovDevice) p.set('device', state.ovDevice);
    if (state.ovModel) p.set('model', state.ovModel);
    p.set('subagent', state.includeSubagent ? '1' : '0');
    p.set('tps_mode', state.tpsMode);
    p.set('interrupted', state.includeInterrupted ? '1' : '0');

    const resp = await apiFetch('/api/v1/stats/overview?' + p.toString());
    const data = await resp.json();
    state.lastOverview = data;
    renderOverview(data);
  }

  function renderOverview(data) {
    const devCount = (data.all_devices || []).length;
    $('#global-badge').textContent = `${devCount} 台设备 · ${data.session_count} 会话 · ${data.total_records} 请求`;
    const t = new Date(data.generated_at_ms);
    $('#updated-at').textContent = '更新于 ' + t.toTimeString().slice(0, 8);
    $('#range-hint').textContent = data.range_hint || '';

    const devOpts = (data.all_devices || []).map((d) => ({ value: d.id, label: d.name || d.id }));
    state.ovDevice = populateSelect($('#ov-device'), devOpts, state.ovDevice, '全部设备');

    const modelOpts = (data.all_models || []).map((m) => ({ value: m.key, label: m.label }));
    state.ovModel = populateSelect($('#ov-model'), modelOpts, state.ovModel, '全部模型');

    renderKPIGrid(data.agg);
    renderTrendChart(data.buckets || []);
    renderModelCompare(data.models || []);
    renderDeviceTable(data.devices || []);
    renderModelTable(data.models || []);
  }

  function renderKPIGrid(agg) {
    const avgOut = agg.total_count > 0 ? Math.floor(agg.output_tokens / agg.total_count) : 0;
    const hasCost = agg.priced_count > 0 || agg.total_count === 0;
    let costFoot = `输入 ${fmtUSD(agg.input_cost_usd, hasCost)} · 缓存输入 ${fmtUSD(agg.cache_input_cost_usd, hasCost)} · 输出 ${fmtUSD(agg.output_cost_usd, hasCost)}`;
    if (agg.unpriced_count > 0) costFoot += ` · ${agg.unpriced_count} 条未定价`;
    const tpsHint = state.tpsMode === 'arithmetic' ? '逐请求算术均值' : 'Token 加权均值';

    $('#kpi-grid').innerHTML = `
      <div class="card kpi-card">
        <div class="kpi-title">请求次数</div>
        <div class="kpi-val">${fmtInt(agg.total_count)}</div>
        <div class="kpi-foot">成功 ${agg.ok_count} · 中断 ${agg.interrupted_count} · 失败 ${agg.failed_count} · ${agg.session_count} 会话</div>
      </div>
      <div class="card kpi-card">
        <div class="kpi-title">输入 Token</div>
        <div class="kpi-inline">
          <span class="kpi-val">${fmtTokens(agg.total_input)}</span>
          ${agg.has_cache_rate ? `<span class="kpi-sub-val ${cacheCls(agg.cache_rate, true)}">(${fmtPct(agg.cache_rate, true)})</span>` : ''}
        </div>
        <div class="kpi-foot">未缓存 ${fmtTokens(agg.input_uncached)} · 缓存输入 ${fmtTokens(agg.cache_read)}</div>
      </div>
      <div class="card kpi-card">
        <div class="kpi-title">输出 Token</div>
        <div class="kpi-val">${fmtTokens(agg.output_tokens)}</div>
        <div class="kpi-foot">${agg.total_count > 0 ? `单次均值 ${fmtTokens(avgOut)} / 次` : '单次均值 --'}</div>
      </div>
      <div class="card kpi-card">
        <div class="kpi-title">总金额（API 估算）</div>
        <div class="kpi-val">${fmtUSD(agg.total_cost_usd, hasCost)}</div>
        <div class="kpi-foot">${esc(costFoot)}</div>
      </div>
      <div class="card kpi-card">
        <div class="kpi-head">
          <span class="kpi-title">平均 TTFT / 耗时</span>
          <span class="kpi-foot">P50 ${fmtDur(agg.p50_ttft_ms, agg.has_ttft)} · P95 ${fmtDur(agg.p95_ttft_ms, agg.has_ttft)}</span>
        </div>
        <div class="kpi-dual">
          <div class="pair">
            <span class="kpi-val ${ttftCls(agg.avg_ttft_ms, agg.has_ttft)}">${fmtDur(agg.avg_ttft_ms, agg.has_ttft)}</span>
            <span class="kpi-foot">TTFT</span>
          </div>
          <div class="pair">
            <span class="kpi-val ${durCls(agg.avg_total_dur_ms, agg.has_total_dur)}">${fmtDur(agg.avg_total_dur_ms, agg.has_total_dur)}</span>
            <span class="kpi-foot">耗时</span>
          </div>
        </div>
      </div>
      <div class="card kpi-card">
        <div class="kpi-head">
          <span class="kpi-title">平均流式TPS / TPS</span>
          <span class="kpi-foot">${tpsHint}</span>
        </div>
        <div class="kpi-dual">
          <div class="pair">
            <span class="kpi-val ${tpsCls(agg.avg_tps, agg.has_tps)}">${fmtTPS(agg.avg_tps, agg.has_tps)}</span>
            <span class="kpi-foot">流式TPS</span>
          </div>
          <div class="pair">
            <span class="kpi-val ${tpsCls(agg.avg_effective_tps, agg.has_effective_tps)}">${fmtTPS(agg.avg_effective_tps, agg.has_effective_tps)}</span>
            <span class="kpi-foot">TPS</span>
          </div>
        </div>
      </div>
    `;
  }

  function renderTrendChart(buckets) {
    const container = $('#trend-chart');
    if (!buckets.length) {
      container.innerHTML = '<div class="empty-state">暂无趋势数据</div>';
      return;
    }

    let maxTotal = 0;
    for (const b of buckets) {
      const tot = b.cache_read + b.input_uncached + b.output_tokens;
      if (tot > maxTotal) maxTotal = tot;
    }
    if (maxTotal <= 0) maxTotal = 1;

    const W = 680, H = 185;
    const padL = 48, padR = 12, padT = 10, padB = 26;
    const plotW = W - padL - padR;
    const plotH = H - padT - padB;
    const step = plotW / buckets.length;
    const barW = Math.max(4, Math.min(28, step * 0.68));

    const gridLines = [];
    for (let i = 0; i <= 4; i++) {
      const val = (maxTotal * i) / 4;
      const y = padT + plotH - (plotH * i) / 4;
      gridLines.push(`<line x1="${padL}" y1="${y.toFixed(1)}" x2="${W - padR}" y2="${y.toFixed(1)}" stroke="var(--border)" stroke-width="1"/>`);
      gridLines.push(`<text x="${padL - 6}" y="${(y + 3).toFixed(1)}" text-anchor="end" fill="var(--text-muted)" font-size="10">${val === 0 ? '0' : fmtTokens(val)}</text>`);
    }

    const labelStep = Math.max(1, Math.ceil(buckets.length / 8));
    const bars = [];
    buckets.forEach((b, idx) => {
      const cx = padL + step * idx + step / 2;
      const x = cx - barW / 2;
      const hCache = (b.cache_read / maxTotal) * plotH;
      const hIn = (b.input_uncached / maxTotal) * plotH;
      const hOut = (b.output_tokens / maxTotal) * plotH;

      let y = padT + plotH;
      const rects = [];
      if (hCache > 0.5) {
        y -= hCache;
        rects.push(`<rect x="${x.toFixed(1)}" y="${y.toFixed(1)}" width="${barW.toFixed(1)}" height="${hCache.toFixed(1)}" rx="2" fill="var(--c-cache)"/>`);
      }
      if (hIn > 0.5) {
        y -= hIn;
        rects.push(`<rect x="${x.toFixed(1)}" y="${y.toFixed(1)}" width="${barW.toFixed(1)}" height="${hIn.toFixed(1)}" rx="2" fill="var(--c-input)"/>`);
      }
      if (hOut > 0.5) {
        y -= hOut;
        rects.push(`<rect x="${x.toFixed(1)}" y="${y.toFixed(1)}" width="${barW.toFixed(1)}" height="${hOut.toFixed(1)}" rx="2" fill="var(--c-output)"/>`);
      }

      const tip = `[${b.label}] ${b.requests} 次请求 · 缓存输入 ${fmtTokens(b.cache_read)} · 输入 ${fmtTokens(b.input_uncached)} · 输出 ${fmtTokens(b.output_tokens)}`;
      bars.push(`<g class="bar-group" data-tip="${esc(tip)}">
        <rect x="${(padL + step * idx).toFixed(1)}" y="${padT}" width="${step.toFixed(1)}" height="${plotH}" fill="transparent"/>
        ${rects.join('')}
        <title>${esc(tip)}</title>
      </g>`);

      if (idx % labelStep === 0 || idx === buckets.length - 1) {
        bars.push(`<text x="${cx.toFixed(1)}" y="${H - 6}" text-anchor="middle" fill="var(--text-muted)" font-size="10">${esc(b.label)}</text>`);
      }
    });

    container.innerHTML = `<svg viewBox="0 0 ${W} ${H}" preserveAspectRatio="none">${gridLines.join('')}${bars.join('')}</svg>`;
    container.querySelectorAll('.bar-group').forEach((g) => {
      g.addEventListener('mouseenter', () => {
        $('#trend-hint').textContent = g.getAttribute('data-tip') || '';
      });
    });
  }

  function renderModelCompare(models) {
    const el = $('#model-compare');
    if (!models.length) {
      el.innerHTML = '<div class="empty-state">暂无模型数据</div>';
      return;
    }
    const top = models.slice(0, 6);
    const vals = top.map((m) => {
      switch (state.chartMetric) {
        case 'cost': return m.agg.total_cost_usd;
        case 'stream_tps': return m.agg.avg_tps;
        case 'tps': return m.agg.avg_effective_tps;
        case 'ttft': return m.agg.avg_ttft_ms;
        default: return m.agg.total_input + m.agg.output_tokens;
      }
    });
    const maxV = Math.max(1e-9, ...vals);

    el.innerHTML = top.map((m, i) => {
      const col = PALETTE[i % PALETTE.length];
      const pct = Math.max(2, Math.min(100, (vals[i] / maxV) * 100));
      let text = '';
      switch (state.chartMetric) {
        case 'cost': text = fmtUSD(m.agg.total_cost_usd, m.agg.priced_count > 0); break;
        case 'stream_tps': text = fmtTPS(m.agg.avg_tps, m.agg.has_tps); break;
        case 'tps': text = fmtTPS(m.agg.avg_effective_tps, m.agg.has_effective_tps); break;
        case 'ttft': text = fmtDur(m.agg.avg_ttft_ms, m.agg.has_ttft); break;
        default: text = fmtTokens(vals[i]);
      }
      return `<div class="compare-item" data-model-key="${esc(m.key)}">
        <div class="compare-top">
          <span>${esc(m.display_name)}</span>
          <span class="bold" style="color:${col}">${esc(text)}</span>
        </div>
        <div class="compare-bar-bg">
          <div class="compare-bar-fill" style="width:${pct.toFixed(1)}%;background:${col}"></div>
        </div>
      </div>`;
    }).join('');

    el.querySelectorAll('.compare-item').forEach((item) => {
      item.addEventListener('click', () => {
        jumpToRequests({ model: item.getAttribute('data-model-key') || '' });
      });
    });
  }

  function sortAggList(list, sortState, nameKey) {
    const out = list.slice();
    out.sort((a, b) => {
      let d = 0;
      switch (sortState.col) {
        case 'name':
        case 'model':
          d = (a[nameKey] || '').toLowerCase().localeCompare((b[nameKey] || '').toLowerCase());
          break;
        case 'reqs': d = a.agg.total_count - b.agg.total_count; break;
        case 'input': d = a.agg.total_input - b.agg.total_input; break;
        case 'output': d = a.agg.output_tokens - b.agg.output_tokens; break;
        case 'cache_input': d = a.agg.cache_read - b.agg.cache_read; break;
        case 'cache_rate': d = a.agg.cache_rate - b.agg.cache_rate; break;
        case 'cost': d = a.agg.total_cost_usd - b.agg.total_cost_usd; break;
        case 'ttft': d = a.agg.avg_ttft_ms - b.agg.avg_ttft_ms; break;
        case 'duration': d = a.agg.avg_total_dur_ms - b.agg.avg_total_dur_ms; break;
        case 'stream_tps': d = a.agg.avg_tps - b.agg.avg_tps; break;
        case 'tps': d = a.agg.avg_effective_tps - b.agg.avg_effective_tps; break;
        default:
          d = (a.agg.total_input + a.agg.output_tokens) - (b.agg.total_input + b.agg.output_tokens);
      }
      return sortState.desc ? -d : d;
    });
    return out;
  }

  function renderDeviceTable(devices) {
    $('#device-summary-title').textContent = `各设备使用汇总（共 ${devices.length} 台设备）`;
    const tbody = $('#device-table tbody');
    if (!devices.length) {
      tbody.innerHTML = '<tr><td colspan="11" class="empty-state">当前窗口暂无设备数据</td></tr>';
      return;
    }
    const sorted = sortAggList(devices, state.deviceSort, 'display_name');
    tbody.innerHTML = sorted.map((d) => {
      const a = d.agg;
      return `<tr data-dev-id="${esc(d.device_id)}">
        <td class="bold">${esc(d.display_name)}</td>
        <td class="num">${a.total_count}</td>
        <td class="num">${fmtTokens(a.total_input)}</td>
        <td class="num">${fmtTokens(a.output_tokens)}</td>
        <td class="num">${fmtTokens(a.cache_read)}</td>
        <td class="num bold ${cacheCls(a.cache_rate, a.has_cache_rate)}">${fmtPct(a.cache_rate, a.has_cache_rate)}</td>
        <td class="num">${fmtUSD(a.total_cost_usd, a.priced_count > 0)}</td>
        <td class="num ${ttftCls(a.avg_ttft_ms, a.has_ttft)}">${fmtDur(a.avg_ttft_ms, a.has_ttft)}</td>
        <td class="num ${durCls(a.avg_total_dur_ms, a.has_total_dur)}">${fmtDur(a.avg_total_dur_ms, a.has_total_dur)}</td>
        <td class="num bold ${tpsCls(a.avg_tps, a.has_tps)}">${fmtTPS(a.avg_tps, a.has_tps)}</td>
        <td class="num bold ${tpsCls(a.avg_effective_tps, a.has_effective_tps)}">${fmtTPS(a.avg_effective_tps, a.has_effective_tps)}</td>
      </tr>`;
    }).join('');
    tbody.querySelectorAll('tr[data-dev-id]').forEach((tr) => {
      tr.addEventListener('click', () => {
        state.ovDevice = tr.getAttribute('data-dev-id') || '';
        refreshActive();
      });
    });
    updateSortHeaders('#device-table', 'dsort', state.deviceSort);
  }

  function renderModelTable(models) {
    $('#model-summary-title').textContent = `各模型使用明细（共 ${models.length} 个模型）`;
    const tbody = $('#model-table tbody');
    if (!models.length) {
      tbody.innerHTML = '<tr><td colspan="11" class="empty-state">当前时间窗口内暂无请求记录</td></tr>';
      return;
    }
    const sorted = sortAggList(models, state.modelSort, 'display_name');
    tbody.innerHTML = sorted.map((m) => {
      const a = m.agg;
      return `<tr data-model-key="${esc(m.key)}">
        <td class="bold">${esc(m.display_name)}</td>
        <td class="num">${a.total_count}</td>
        <td class="num">${fmtTokens(a.total_input)}</td>
        <td class="num">${fmtTokens(a.output_tokens)}</td>
        <td class="num">${fmtTokens(a.cache_read)}</td>
        <td class="num bold ${cacheCls(a.cache_rate, a.has_cache_rate)}">${fmtPct(a.cache_rate, a.has_cache_rate)}</td>
        <td class="num">${fmtUSD(a.total_cost_usd, a.priced_count > 0)}</td>
        <td class="num ${ttftCls(a.avg_ttft_ms, a.has_ttft)}">${fmtDur(a.avg_ttft_ms, a.has_ttft)}</td>
        <td class="num ${durCls(a.avg_total_dur_ms, a.has_total_dur)}">${fmtDur(a.avg_total_dur_ms, a.has_total_dur)}</td>
        <td class="num bold ${tpsCls(a.avg_tps, a.has_tps)}">${fmtTPS(a.avg_tps, a.has_tps)}</td>
        <td class="num bold ${tpsCls(a.avg_effective_tps, a.has_effective_tps)}">${fmtTPS(a.avg_effective_tps, a.has_effective_tps)}</td>
      </tr>`;
    }).join('');
    tbody.querySelectorAll('tr[data-model-key]').forEach((tr) => {
      tr.addEventListener('click', () => {
        jumpToRequests({ model: tr.getAttribute('data-model-key') || '', device: state.ovDevice });
      });
    });
    updateSortHeaders('#model-table', 'msort', state.modelSort);
  }

  function updateSortHeaders(tableSel, dataAttr, sortState) {
    $$(tableSel + ' th').forEach((th) => {
      const old = th.querySelector('.sort-ind');
      if (old) old.remove();
      if (th.dataset[dataAttr] === sortState.col) {
        const span = document.createElement('span');
        span.className = 'sort-ind';
        span.textContent = sortState.desc ? '▼' : '▲';
        th.appendChild(span);
      }
    });
  }

  function buildRequestParams(includePaging) {
    const p = new URLSearchParams();
    if (state.reqDevice) p.set('device', state.reqDevice);
    if (state.reqModel) p.set('model', state.reqModel);
    if (state.reqStatus !== '0') p.set('status', state.reqStatus);
    if (state.reqSearch.trim()) p.set('q', state.reqSearch.trim());
    p.set('subagent', state.includeSubagent ? '1' : '0');
    p.set('tps_mode', state.tpsMode);
    p.set('interrupted', state.includeInterrupted ? '1' : '0');
    p.set('sort', state.reqSort.col);
    p.set('desc', state.reqSort.desc ? '1' : '0');
    if (includePaging) {
      p.set('page', String(state.reqPage));
      p.set('page_size', String(state.reqPageSize));
    }
    return p;
  }

  async function loadRequests() {
    const resp = await apiFetch('/api/v1/stats/requests?' + buildRequestParams(true).toString());
    const data = await resp.json();
    state.lastRequests = data;
    state.reqPage = data.page;
    renderRequests(data);
  }

  function renderRequests(data) {
    const devOpts = (data.all_devices || []).map((d) => ({ value: d.id, label: d.name || d.id }));
    state.reqDevice = populateSelect($('#req-device'), devOpts, state.reqDevice, '全部设备');

    const modelOpts = (data.all_models || []).map((m) => ({ value: m.key, label: m.label }));
    state.reqModel = populateSelect($('#req-model'), modelOpts, state.reqModel, '全部模型');

    const a = data.agg;
    const hasCost = a.priced_count > 0 || a.total_count === 0;
    $('#req-summary-bar').innerHTML = [
      ['筛选请求', `${a.total_count} 条`, ''],
      ['输入', fmtTokens(a.total_input), ''],
      ['输出', fmtTokens(a.output_tokens), ''],
      ['缓存输入', fmtTokens(a.cache_read), ''],
      ['缓存率', fmtPct(a.cache_rate, a.has_cache_rate), cacheCls(a.cache_rate, a.has_cache_rate)],
      ['金额', fmtUSD(a.total_cost_usd, hasCost), ''],
      ['平均 TTFT', fmtDur(a.avg_ttft_ms, a.has_ttft), ttftCls(a.avg_ttft_ms, a.has_ttft)],
      ['平均耗时', fmtDur(a.avg_total_dur_ms, a.has_total_dur), durCls(a.avg_total_dur_ms, a.has_total_dur)],
      ['流式TPS', fmtTPS(a.avg_tps, a.has_tps), tpsCls(a.avg_tps, a.has_tps)],
      ['TPS', fmtTPS(a.avg_effective_tps, a.has_effective_tps), tpsCls(a.avg_effective_tps, a.has_effective_tps)],
    ].map(([k, v, cls]) => `<div class="summary-kv"><span class="k">${k}:</span><span class="v ${cls}">${esc(v)}</span></div>`).join('');

    const tbody = $('#req-table tbody');
    const rows = data.rows || [];
    if (!rows.length) {
      tbody.innerHTML = '<tr><td colspan="13" class="empty-state">没有符合筛选条件的请求记录</td></tr>';
    } else {
      tbody.innerHTML = rows.map((r, idx) => `
        <tr data-idx="${idx}" class="${r.id === state.selectedReqId ? 'selected' : ''}">
          <td>${fmtTimeShort(r.timestamp_ms)}</td>
          <td>${esc(r.device_name)}</td>
          <td>${esc(r.model_display)}</td>
          <td class="num">${fmtTokens(r.total_input)}</td>
          <td class="num">${fmtTokens(r.output_tokens)}</td>
          <td class="num">${fmtTokens(r.cache_read)}</td>
          <td class="num bold ${cacheCls(r.cache_rate, r.has_cache_rate)}">${fmtPct(r.cache_rate, r.has_cache_rate)}</td>
          <td class="num">${fmtUSD(r.cost_usd, r.has_cost)}</td>
          <td class="num ${ttftCls(r.ttft_ms, r.ttft_ms > 0)}">${fmtDur(r.ttft_ms, r.ttft_ms > 0)}</td>
          <td class="num ${durCls(r.total_dur_ms, r.total_dur_ms > 0)}">${fmtDur(r.total_dur_ms, r.total_dur_ms > 0)}</td>
          <td class="num bold ${tpsCls(r.tps, r.has_tps)}">${fmtTPS(r.tps, r.has_tps)}</td>
          <td class="num bold ${tpsCls(r.effective_tps, r.has_effective_tps)}">${fmtTPS(r.effective_tps, r.has_effective_tps)}</td>
          <td class="center ${statusCls(r.status)}">● ${esc(r.status_label)}</td>
        </tr>
      `).join('');

      tbody.querySelectorAll('tr[data-idx]').forEach((tr) => {
        tr.addEventListener('click', () => {
          const r = rows[Number(tr.getAttribute('data-idx'))];
          if (r) {
            state.selectedReqId = r.id;
            tbody.querySelectorAll('tr').forEach((x) => x.classList.remove('selected'));
            tr.classList.add('selected');
            openDetailDrawer(r);
          }
        });
      });
    }

    updateSortHeaders('#req-table', 'rsort', state.reqSort);
    $('#req-page-info').textContent = `共 ${data.total} 条 · 第 ${data.page} / ${data.total_pages} 页`;
    $('#pg-first').disabled = data.page <= 1;
    $('#pg-prev').disabled = data.page <= 1;
    $('#pg-next').disabled = data.page >= data.total_pages;
    $('#pg-last').disabled = data.page >= data.total_pages;
  }

  function openDetailDrawer(r) {
    const statusBadge = r.status === 2 ? 'badge-danger' : r.status === 1 ? 'badge-warn' : 'badge-ok';
    let ctxRow = '';
    if (r.context_size > 0) {
      const ctxStr = r.context_limit > 0
        ? `${fmtTokens(r.context_size)} / ${fmtTokens(r.context_limit)} (${((r.context_size / r.context_limit) * 100).toFixed(1)}%)`
        : fmtTokens(r.context_size);
      ctxRow = `<div class="detail-row"><span class="dk">上下文占用</span><span class="dv">${esc(ctxStr)}</span></div>`;
    }
    $('#detail-body').innerHTML = `
      <div class="toolbar-group">
        <span class="badge ${statusBadge}">${esc(r.status_label)}</span>
        <span class="badge">${esc(r.device_name)}</span>
        ${r.is_subagent ? '<span class="badge">Subagent</span>' : ''}
        <span class="bold">${esc(r.model_display)}</span>
      </div>
      <div class="detail-sec">Token 与金额</div>
      <div class="detail-row"><span class="dk">输入</span><span class="dv">${fmtInt(r.total_input)}</span></div>
      <div class="detail-row"><span class="dk">未缓存输入</span><span class="dv">${fmtInt(r.input_uncached)}</span></div>
      <div class="detail-row"><span class="dk">缓存输入</span><span class="dv">${fmtInt(r.cache_read)} (${fmtPct(r.cache_rate, r.has_cache_rate)})</span></div>
      ${r.cache_creation > 0 ? `<div class="detail-row"><span class="dk">缓存写入</span><span class="dv">${fmtInt(r.cache_creation)}</span></div>` : ''}
      <div class="detail-row"><span class="dk">输出</span><span class="dv">${fmtInt(r.output_tokens)}</span></div>
      ${r.has_cost ? `<div class="detail-row"><span class="dk">金额（API 估算）</span><span class="dv bold">${fmtUSD(r.cost_usd, true)}</span></div>` : ''}
      ${ctxRow}
      <div class="detail-sec">耗时与吞吐</div>
      <div class="detail-row"><span class="dk">发起时间</span><span class="dv">${fmtTimeFull(r.timestamp_ms)}</span></div>
      ${r.first_token_ms ? `<div class="detail-row"><span class="dk">首字到达</span><span class="dv">${fmtTimeFull(r.first_token_ms)}</span></div>` : ''}
      ${r.completed_ms ? `<div class="detail-row"><span class="dk">响应完成</span><span class="dv">${fmtTimeFull(r.completed_ms)}</span></div>` : ''}
      <div class="detail-row"><span class="dk">TTFT</span><span class="dv">${fmtDur(r.ttft_ms, r.ttft_ms > 0)}</span></div>
      <div class="detail-row"><span class="dk">生成耗时</span><span class="dv">${fmtDur(r.stream_dur_ms, r.stream_dur_ms > 0)}</span></div>
      <div class="detail-row"><span class="dk">总耗时</span><span class="dv">${fmtDur(r.total_dur_ms, r.total_dur_ms > 0)}</span></div>
      <div class="detail-row"><span class="dk">流式TPS / TPS</span><span class="dv">${fmtTPS(r.tps, r.has_tps)} / ${fmtTPS(r.effective_tps, r.has_effective_tps)}</span></div>
      <div class="detail-sec">来源与标识</div>
      <div class="detail-row"><span class="dk">所属设备</span><span class="dv">${esc(r.device_name)}</span></div>
      <div class="detail-row"><span class="dk">所属会话</span><span class="dv">${esc(r.conversation_title || '(无标题)')}</span></div>
      ${r.workspace ? `<div class="detail-row"><span class="dk">工作区</span><span class="dv">${esc(r.workspace)}</span></div>` : ''}
      <div class="detail-row"><span class="dk">基础模型 ID</span><span class="dv">${esc(r.model_base)}</span></div>
      ${r.response_id ? `<div class="detail-row"><span class="dk">Response ID</span><span class="dv">${esc(r.response_id)}</span></div>` : ''}
    `;
    $('#detail-backdrop').classList.remove('hidden');
    $('#detail-drawer').classList.remove('hidden');
  }

  function closeDetailDrawer() {
    $('#detail-backdrop').classList.add('hidden');
    $('#detail-drawer').classList.add('hidden');
  }

  function switchTab(tab) {
    state.activeTab = tab;
    $$('.tab').forEach((b) => b.classList.toggle('active', b.dataset.tab === tab));
    $('#view-overview').classList.toggle('hidden', tab !== 'overview');
    $('#view-requests').classList.toggle('hidden', tab !== 'requests');
    refreshActive();
  }

  function jumpToRequests(opts) {
    if (opts.model !== undefined) state.reqModel = opts.model;
    if (opts.device !== undefined) state.reqDevice = opts.device;
    state.reqPage = 1;
    switchTab('requests');
  }

  async function refreshActive() {
    try {
      if (state.activeTab === 'overview') {
        await loadOverview();
      } else {
        await loadRequests();
      }
    } catch (e) {
      if (e && e.message !== 'unauthorized') {
        $('#updated-at').textContent = '刷新失败: ' + e.message;
      }
    }
  }

  function startAutoRefresh() {
    stopAutoRefresh();
    if (state.refreshMs > 0) {
      state.refreshTimer = setInterval(refreshActive, state.refreshMs);
    }
  }

  function stopAutoRefresh() {
    if (state.refreshTimer) {
      clearInterval(state.refreshTimer);
      state.refreshTimer = null;
    }
  }

  async function exportCSV() {
    try {
      const resp = await apiFetch('/api/v1/stats/export.csv?' + buildRequestParams(false).toString());
      const blob = await resp.blob();
      const url = URL.createObjectURL(blob);
      const a = document.createElement('a');
      a.href = url;
      a.download = `agy-stats-${new Date().toISOString().slice(0, 19).replace(/[:T]/g, '-')}.csv`;
      document.body.appendChild(a);
      a.click();
      a.remove();
      URL.revokeObjectURL(url);
    } catch (e) {
      alert('导出 CSV 失败: ' + (e.message || e));
    }
  }

  function bindEvents() {
    $('#auth-form').addEventListener('submit', async (ev) => {
      ev.preventDefault();
      state.token = $('#auth-token-input').value.trim();
      try {
        await apiFetch('/api/v1/health');
        localStorage.setItem(LS_TOKEN, state.token);
        showAppShell();
        await refreshActive();
        startAutoRefresh();
      } catch (e) {
        $('#auth-error').textContent = '验证失败：密钥不正确或服务不可达';
        $('#auth-error').classList.remove('hidden');
      }
    });

    $$('.tab').forEach((b) => b.addEventListener('click', () => switchTab(b.dataset.tab)));
    $('#btn-refresh').addEventListener('click', refreshActive);
    $('#btn-theme').addEventListener('click', () => {
      const cur = document.documentElement.getAttribute('data-theme');
      applyTheme(cur === 'dark' ? 'light' : 'dark');
    });

    // Overview controls
    $$('#window-seg button').forEach((b) => {
      b.addEventListener('click', () => {
        $$('#window-seg button').forEach((x) => x.classList.remove('active'));
        b.classList.add('active');
        state.window = b.dataset.win;
        const isCustom = state.window === 'custom';
        $('#custom-range-row').classList.toggle('hidden', !isCustom);
        if (!isCustom) refreshActive();
      });
    });

    $('#btn-apply-custom').addEventListener('click', () => {
      state.customStart = $('#custom-start').value;
      state.customEnd = $('#custom-end').value;
      refreshActive();
    });

    $('#ov-device').addEventListener('change', (e) => { state.ovDevice = e.target.value; refreshActive(); });
    $('#ov-model').addEventListener('change', (e) => { state.ovModel = e.target.value; refreshActive(); });

    $$('#metric-seg button').forEach((b) => {
      b.addEventListener('click', () => {
        $$('#metric-seg button').forEach((x) => x.classList.remove('active'));
        b.classList.add('active');
        state.chartMetric = b.dataset.metric;
        if (state.lastOverview) renderModelCompare(state.lastOverview.models || []);
      });
    });

    $$('#device-table th[data-dsort]').forEach((th) => {
      th.addEventListener('click', () => {
        const col = th.dataset.dsort;
        if (state.deviceSort.col === col) state.deviceSort.desc = !state.deviceSort.desc;
        else state.deviceSort = { col, desc: col !== 'name' };
        if (state.lastOverview) renderDeviceTable(state.lastOverview.devices || []);
      });
    });

    $$('#model-table th[data-msort]').forEach((th) => {
      th.addEventListener('click', () => {
        const col = th.dataset.msort;
        if (state.modelSort.col === col) state.modelSort.desc = !state.modelSort.desc;
        else state.modelSort = { col, desc: col !== 'model' };
        if (state.lastOverview) renderModelTable(state.lastOverview.models || []);
      });
    });

    // Requests controls
    $('#req-device').addEventListener('change', (e) => { state.reqDevice = e.target.value; state.reqPage = 1; loadRequests(); });
    $('#req-model').addEventListener('change', (e) => { state.reqModel = e.target.value; state.reqPage = 1; loadRequests(); });
    $('#req-status').addEventListener('change', (e) => { state.reqStatus = e.target.value; state.reqPage = 1; loadRequests(); });

    let searchTimer = null;
    $('#req-search').addEventListener('input', (e) => {
      state.reqSearch = e.target.value;
      state.reqPage = 1;
      clearTimeout(searchTimer);
      searchTimer = setTimeout(loadRequests, 220);
    });

    $$('#req-table th[data-rsort]').forEach((th) => {
      th.addEventListener('click', () => {
        const col = th.dataset.rsort;
        if (state.reqSort.col === col) state.reqSort.desc = !state.reqSort.desc;
        else state.reqSort = { col, desc: col !== 'model' && col !== 'device' };
        state.reqPage = 1;
        loadRequests();
      });
    });

    $('#req-page-size').addEventListener('change', (e) => { state.reqPageSize = Number(e.target.value) || 50; state.reqPage = 1; loadRequests(); });
    $('#pg-first').addEventListener('click', () => { state.reqPage = 1; loadRequests(); });
    $('#pg-prev').addEventListener('click', () => { state.reqPage = Math.max(1, state.reqPage - 1); loadRequests(); });
    $('#pg-next').addEventListener('click', () => { state.reqPage += 1; loadRequests(); });
    $('#pg-last').addEventListener('click', () => { if (state.lastRequests) { state.reqPage = state.lastRequests.total_pages; loadRequests(); } });
    $('#btn-export-csv').addEventListener('click', exportCSV);

    // Drawer & Settings modal
    $('#btn-close-drawer').addEventListener('click', closeDetailDrawer);
    $('#detail-backdrop').addEventListener('click', closeDetailDrawer);
    $('#btn-settings').addEventListener('click', () => $('#settings-modal').classList.remove('hidden'));
    $('#btn-close-settings').addEventListener('click', () => $('#settings-modal').classList.add('hidden'));
    $('#settings-modal').addEventListener('click', (e) => { if (e.target.id === 'settings-modal') $('#settings-modal').classList.add('hidden'); });

    $('#set-refresh').addEventListener('change', (e) => { state.refreshMs = Number(e.target.value) || 0; startAutoRefresh(); });
    $('#set-tps-mode').addEventListener('change', (e) => { state.tpsMode = e.target.value; refreshActive(); });
    $('#set-subagent').addEventListener('change', (e) => { state.includeSubagent = e.target.checked; refreshActive(); });
    $('#set-interrupted').addEventListener('change', (e) => { state.includeInterrupted = e.target.checked; refreshActive(); });
    $('#btn-logout').addEventListener('click', () => {
      localStorage.removeItem(LS_TOKEN);
      state.token = '';
      $('#settings-modal').classList.add('hidden');
      showAuthGate('');
    });

    document.addEventListener('keydown', (e) => {
      if (e.key === 'Escape') {
        closeDetailDrawer();
        $('#settings-modal').classList.add('hidden');
      }
    });
  }

  async function init() {
    applyTheme(localStorage.getItem(LS_THEME) || '');
    bindEvents();

    // Default custom range inputs to today 00:00 ~ now
    const now = new Date();
    const pad = (x) => String(x).padStart(2, '0');
    const localISO = (d) => `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`;
    const startOfDay = new Date(now.getFullYear(), now.getMonth(), now.getDate(), 0, 0);
    $('#custom-start').value = localISO(startOfDay);
    $('#custom-end').value = localISO(now);

    try {
      const infoResp = await fetch('/api/v1/auth-info');
      const info = await infoResp.json();
      state.authRequired = !!info.auth_required;
      if (info.server_name) {
        document.title = `${info.server_name} · Antigravity CLI 用量统计`;
      }
      if (state.authRequired && !state.token) {
        showAuthGate('');
        return;
      }
      await apiFetch('/api/v1/health');
      showAppShell();
      await refreshActive();
      startAutoRefresh();
    } catch (e) {
      if (state.authRequired) {
        showAuthGate('请输入有效的访问密钥');
      } else {
        showAppShell();
        $('#updated-at').textContent = '连接服务端失败';
      }
    }
  }

  init();
})();
