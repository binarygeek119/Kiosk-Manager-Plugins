const express = require('express');
const axios = require('axios');
const Database = require('better-sqlite3');
const fs = require('fs');
const path = require('path');
const { spawn } = require('child_process');

const ROOT = __dirname;
const CONFIG = path.join(ROOT, 'config');
const POSTERS = path.join(ROOT, 'posters');
const PORT = Number(process.env.PORT || 9890);
fs.mkdirSync(CONFIG, { recursive: true }); fs.mkdirSync(POSTERS, { recursive: true });
const db = new Database(path.join(CONFIG, 'metedata.db'));
db.exec(`CREATE TABLE IF NOT EXISTS settings (key TEXT PRIMARY KEY, value TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS items (id TEXT PRIMARY KEY, library_id TEXT NOT NULL, library_type TEXT NOT NULL, title TEXT NOT NULL, tagline TEXT, year INTEGER, official_rating TEXT, studio TEXT, actors_json TEXT, runtime_ticks INTEGER, poster_path TEXT, last_synced INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS sessions (id TEXT PRIMARY KEY, item_id TEXT, position_ticks INTEGER, runtime_ticks INTEGER, is_paused INTEGER, last_updated INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS sync_log (id INTEGER PRIMARY KEY AUTOINCREMENT, started_at INTEGER, completed_at INTEGER, items_synced INTEGER, posters_downloaded INTEGER, status TEXT, error TEXT);`);
const getSetting = (key, fallback = '') => db.prepare('SELECT value FROM settings WHERE key=?').get(key)?.value ?? fallback;
const setSetting = (key, value) => db.prepare('INSERT OR REPLACE INTO settings(key,value) VALUES(?,?)').run(key, String(value));
const config = () => ({ jellyfinUrl: getSetting('jellyfinUrl'), apiKey: getSetting('apiKey'), userId: getSetting('userId'), movieLibrary: getSetting('movieLibrary'), threeDLibrary: getSetting('threeDLibrary'), syncInterval: Number(getSetting('syncInterval', 21600)), assignments: JSON.parse(getSetting('assignments', '{}')) });
const jf = () => { const c = config(); if (!c.jellyfinUrl || !c.apiKey || !c.userId) throw new Error('Configure Jellyfin URL, API key, and user ID first'); return axios.create({ baseURL: c.jellyfinUrl.replace(/\/$/, ''), headers: { 'X-Emby-Authorization': `MediaBrowser Client=ScreenStage 2, Device=Kiosk Manager, DeviceId=screenstage-2, Version=1.0.0, Token=${c.apiKey}` }, timeout: 20000 }); };

async function sync() {
  const started = Date.now(); let count = 0; let posters = 0;
  try {
    const c = config(); const api = jf();
    const libraries = [{ id: c.movieLibrary, type: 'movies' }, { id: c.threeDLibrary, type: '3d-movies' }].filter(x => x.id);
    for (const library of libraries) {
      const response = await api.get(`/Users/${c.userId}/Items`, { params: { ParentId: library.id, Recursive: true, IncludeItemTypes: 'Movie', Fields: 'Overview,People,Studios,OfficialRating,RunTimeTicks,Taglines,ProductionYear,ImageTags', Limit: 10000 } });
      for (const item of response.data.Items || []) {
        const posterPath = path.join(POSTERS, `${item.Id}.jpg`);
        if (!fs.existsSync(posterPath) && item.ImageTags?.Primary) { const image = await api.get(`/Items/${item.Id}/Images/Primary`, { responseType: 'arraybuffer', params: { api_key: c.apiKey, quality: 90 } }); fs.writeFileSync(posterPath, image.data); posters++; }
        const actors = (item.People || []).filter(p => ['Actor', 'Actress'].includes(p.Type)).slice(0, 5).map(p => p.Name);
        db.prepare(`INSERT OR REPLACE INTO items(id,library_id,library_type,title,tagline,year,official_rating,studio,actors_json,runtime_ticks,poster_path,last_synced) VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`).run(item.Id, library.id, library.type, item.Name || 'Untitled', (item.Taglines || [])[0] || item.Overview || '', item.ProductionYear || null, item.OfficialRating || '', (item.Studios || [])[0]?.Name || '', JSON.stringify(actors), item.RunTimeTicks || 0, fs.existsSync(posterPath) ? posterPath : '', Date.now()); count++;
      }
    }
    db.prepare('INSERT INTO sync_log(started_at,completed_at,items_synced,posters_downloaded,status) VALUES(?,?,?,?,?)').run(started, Date.now(), count, posters, 'completed');
  } catch (error) { db.prepare('INSERT INTO sync_log(started_at,completed_at,items_synced,posters_downloaded,status,error) VALUES(?,?,?,?,?,?)').run(started, Date.now(), count, posters, 'failed', error.message); throw error; }
}
async function sessions() { try { const response = await jf().get('/Sessions'); db.prepare('DELETE FROM sessions').run(); for (const s of response.data || []) if (s.NowPlayingItem?.Id) db.prepare('INSERT INTO sessions VALUES(?,?,?,?,?,?)').run(s.Id, s.NowPlayingItem.Id, s.PlayState?.PositionTicks || 0, s.NowPlayingItem.RunTimeTicks || 0, s.PlayState?.IsPaused ? 1 : 0, Date.now()); } catch (_) {} }
function displayItem(screen) { const c = config(); const session = db.prepare('SELECT s.*,i.* FROM sessions s JOIN items i ON i.id=s.item_id WHERE s.is_paused=0 ORDER BY s.last_updated DESC LIMIT 1').get(); if (session) return session; const type = c.assignments[screen] || 'movies'; const items = db.prepare('SELECT * FROM items WHERE library_type=? ORDER BY title').all(type); if (!items.length) return null; const index = Math.abs([...screen].reduce((a,ch) => a + ch.charCodeAt(0), 0)) % items.length; return items[index]; }
function spawnDisplays() { const c = config(); for (const [screen] of Object.entries(c.assignments)) { const url = `http://127.0.0.1:${PORT}/display?screen=${encodeURIComponent(screen)}`; spawn(process.env.ELECTRON_BIN || '/opt/kiosk-manager/node_modules/.bin/electron', ['--no-sandbox', '/opt/kiosk-manager/electron/main.js', `--screen=${screen}`, `--url=${url}`], { detached: true, stdio: 'ignore', env: { ...process.env, DISPLAY: process.env.DISPLAY || ':0', ELECTRON_DISABLE_SANDBOX: '1' } }).unref(); } }
const app = express(); app.use(express.json()); app.use('/posters', express.static(POSTERS)); app.use(express.static(path.join(ROOT, 'public')));
app.get('/', (_req, res) => res.redirect('/settings.html'));
app.get('/settings', (_req, res) => res.sendFile(path.join(ROOT, 'public', 'settings.html')));
app.get('/api/settings', (_req,res) => res.json(config())); app.post('/api/settings', (req,res) => { for (const [key,value] of Object.entries(req.body || {})) if (['jellyfinUrl','apiKey','userId','movieLibrary','threeDLibrary','syncInterval','assignments'].includes(key)) setSetting(key, typeof value === 'object' ? JSON.stringify(value) : value); res.json({ success:true, settings:config() }); });
app.get('/api/libraries', async (_req,res) => { try { const data=(await jf().get(`/Users/${config().userId}/Views`)).data; res.json({ libraries:(data.Items||[]).filter(x=>x.CollectionType==='movies').map(x=>({id:x.Id,name:x.Name})) }); } catch(e) { res.status(400).json({error:e.message}); } });
app.post('/api/sync', async (_req,res) => { sync().then(()=>sessions()).catch(()=>{}); res.json({ started:true }); }); app.get('/api/status', (_req,res) => res.json({ lastSync: db.prepare('SELECT * FROM sync_log ORDER BY id DESC LIMIT 1').get(), items: db.prepare('SELECT COUNT(*) count FROM items').get().count }));
app.get('/display', (req,res) => { const item=displayItem(req.query.screen || 'default'); if (!item) return res.send('<body style="background:#000;color:#fff"><h1>Configure ScreenStage 2</h1></body>'); const progress=item.runtime_ticks ? Math.min(100, Math.round((item.position_ticks||0)/item.runtime_ticks*100)) : 0; res.send(`<!doctype html><html><head><meta name="viewport" content="width=device-width"><style>html,body{margin:0;height:100%;background:#050505;color:#fff;font-family:system-ui}main{height:100%;display:grid;grid-template-rows:42% 58%;overflow:hidden}.poster{background:url('/posters/${item.id}.jpg') center/contain no-repeat}.info{padding:2vh 4vw;background:#111}h1{font-size:clamp(20px,4vw,70px);margin:.1em 0}p{font-size:clamp(13px,1.8vw,28px);margin:.4em 0;color:#ddd}.bar{height:12px;background:#444;border-radius:8px}.fill{height:100%;width:${progress}%;background:#39d98a;border-radius:8px}.meta{display:flex;gap:2vw;flex-wrap:wrap}</style></head><body><main><div class="poster"></div><section class="info"><h1>${escapeHtml(item.title)}</h1><p>${escapeHtml(item.tagline || '')}</p><div class="meta"><p>Actors: ${escapeHtml(JSON.parse(item.actors_json || '[]').join(', '))}</p><p>Studio: ${escapeHtml(item.studio || '')}</p><p>Rating: ${escapeHtml(item.official_rating || '')}</p></div><div class="bar"><div class="fill"></div></div><p>${format(item.position_ticks)} &nbsp;&nbsp; ${format(item.runtime_ticks)}</p></section></main></body></html>`); });
function escapeHtml(v=''){return String(v).replace(/[&<>"']/g,c=>({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[c]));} function format(t=0){return new Date(Number(t)/10000).toISOString().slice(11,19);}
app.listen(PORT, () => { setInterval(()=>sessions(), 10000); setInterval(()=>sync().catch(()=>{}), Math.max(3600000, config().syncInterval*1000)); sync().then(()=>sessions()).catch(()=>{}); setTimeout(spawnDisplays, 3000); console.log(`ScreenStage 2 listening on ${PORT}`); });
