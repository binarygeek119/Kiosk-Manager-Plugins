const os = require('os');

/** Plugin entrypoint contract. The manager supplies its private data path. */
module.exports = {
  async onLoad(context) {
    const path = require('path');
    const Database = require('better-sqlite3');
    const database = new Database(path.join(context.dataDirectory, 'data.db'));
    database.exec('CREATE TABLE IF NOT EXISTS visits (id INTEGER PRIMARY KEY, last_seen TEXT NOT NULL)');
    database.prepare('INSERT OR REPLACE INTO visits (id, last_seen) VALUES (1, datetime(\'now\'))').run();
    database.close();
  },
  async onUnload() {},
  getInfo() {
    return { platform: process.platform, hostname: os.hostname(), memory: os.totalmem() };
  }
};
