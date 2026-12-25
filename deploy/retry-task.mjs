// 运维用：命令行重试某个任务，并打印带时间戳的阶段/进度日志与各阶段耗时。
// 用法（需读取服务端 env；建议用 systemd-run 脱离 SSH 会话，避免断线导致进程被杀）：
//   sudo systemd-run --unit=ytstudy-retry --collect \
//     --property=StandardOutput=append:/tmp/ytstudy-retry.log \
//     --property=StandardError=append:/tmp/ytstudy-retry.log \
//     /usr/local/bin/node --env-file=/etc/ytstudy/youtube.env \
//     /opt/youtube/deploy/retry-task.mjs <taskId>
// 也可直接前台运行：sudo node --env-file=/etc/ytstudy/youtube.env deploy/retry-task.mjs <taskId>
import * as db from '../lib/db.js';
import { enqueue } from '../lib/pipeline.js';

const id = process.argv[2];
if (!id) { console.error('usage: retry-task.mjs <taskId>'); process.exit(2); }
const row = db.getTaskRow(id);
if (!row) { console.error('no such task:', id); process.exit(2); }

const clock = (ms = Date.now()) => new Date(ms).toTimeString().slice(0, 8);
const sec = (ms) => (ms / 1000).toFixed(1) + 's';
const totalStart = Date.now();
console.log(`[${clock()}] 任务 ${id} 开始重试：${row.title || ''}（${row.duration || '?'}s）`);
console.log(`[${clock()}] before: status=${row.status} stage=${row.stage} progress=${row.progress} error=${JSON.stringify(String(row.error || '').slice(0, 160))}`);

db.updateTask(id, { status: 'queued', stage: '排队中', progress: 0, error: null });
enqueue(id);

let lastKey = '';
let lastStage = '';
let stageStart = totalStart;
const stageTimes = [];

const timer = setInterval(() => {
  let r;
  try { r = db.getTaskRow(id); } catch (e) { console.warn(`[${clock()}] 读取任务失败: ${e.message}`); return; }
  if (!r) return;
  const now = Date.now();
  const key = `${r.status}|${r.stage}|${r.progress}`;
  if (key !== lastKey) {
    if (r.stage !== lastStage) {
      if (lastStage) {
        const d = now - stageStart;
        stageTimes.push({ stage: lastStage, ms: d });
        console.log(`[${clock(now)}] （上一阶段「${lastStage}」耗时 ${sec(d)}）`);
      }
      lastStage = r.stage;
      stageStart = now;
    }
    console.log(`[${clock(now)}] +${sec(now - totalStart)}  ${r.status}  ${r.stage}  ${r.progress}%${r.error ? '  error=' + JSON.stringify(String(r.error).slice(0, 200)) : ''}`);
    lastKey = key;
  }
  if (['ready', 'error', 'cancelled'].includes(r.status)) {
    clearInterval(timer);
    stageTimes.push({ stage: lastStage || r.stage, ms: now - stageStart });
    console.log(`[${clock(now)}] ===== 结束：status=${r.status} total=${sec(now - totalStart)} =====`);
    console.log('阶段耗时汇总：' + stageTimes.map((x) => `${x.stage} ${sec(x.ms)}`).join(' | '));
    try {
      const t = db.getTask(id);
      const tr = t.transcript || {};
      console.log(`字幕：lang=${tr.lang} source=${tr.source} segments=${(tr.segments || []).length}`);
      if ((tr.segments || []).length) console.log('seg0: ' + JSON.stringify(tr.segments[0]));
      console.log('doc intro: ' + String(t.doc?.intro || '').slice(0, 80));
      console.log('quiz questions: ' + (t.quiz?.questions?.length ?? 0));
    } catch (e) { console.warn('读取产出失败: ' + e.message); }
    process.exit(r.status === 'ready' ? 0 : 1);
  }
}, 2000);
