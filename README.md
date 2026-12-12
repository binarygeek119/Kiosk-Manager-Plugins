# Kiosk Manager Plugins

Official and community plugins for **Kiosk Manager** - a web-based management interface for Ubuntu Display OS multi-display kiosk systems.

Repository: [github.com/binarygeek119/Kiosk-Manager-Plugins](https://github.com/binarygeek119/Kiosk-Manager-Plugins)

## Available Plugins

### Official Plugins

| Plugin | Version | Description |
|--------|---------|-------------|
| **screenstage-2** | 1.0.0 | Native Jellyfin movie and 3D movie poster displays with playback progress |
| **example-system-info** | 1.0.0 | Example plugin demonstrating plugin UI, API, and database |

## Plugin Installation

### Via Kiosk Manager UI

1. Open Kiosk Manager web UI
2. Navigate to **Plugin Store** (or **Store** in sidebar)
3. Browse available plugins
4. Click **Install** on the desired plugin
5. Go to **Plugins** page to manage installed plugins

### Manual Installation

1. Download the plugin `.tar.gz` file
2. Extract to `/var/lib/kiosk-manager/plugins/<plugin-name>/`
3. Register in database:
   ```bash
   sudo node -e "
   const D=require('/opt/kiosk-manager/node_modules/better-sqlite3');
   const fs=require('fs');
   const p='/var/lib/kiosk-manager/plugins/<plugin-name>';
   const d=new D('/var/lib/kiosk-manager/data.db');
   const m=JSON.parse(fs.readFileSync(p+'/manifest.json'));
   d.prepare('INSERT OR REPLACE INTO plugins (name,version,enabled,repository,manifest_json,updated_at) VALUES (?,?,?,?,?,CURRENT_TIMESTAMP)').run(m.name,m.version,1,'manual',JSON.stringify(m));
   d.close();
   "
   ```
4. Restart Kiosk Manager: `sudo systemctl restart kiosk-manager`

## Plugin Development

### Plugin Structure

```
my-plugin/
├── manifest.json          # Plugin metadata
├── package.json           # Node.js dependencies
├── index.js              # Plugin entry point (optional)
├── ui/                   # UI components
│   └── index.html        # Main UI page
├── api/                  # API endpoints (optional)
│   └── index.js
└── README.md             # Plugin documentation
```

### Manifest Format

```json
{
  "name": "my-plugin",
  "version": "1.0.0",
  "description": "Plugin description",
  "author": "Author Name",
  "permissions": ["database", "ui", "api", "network", "system"],
  "runtime": "process",
  "port": 9891,
  "entry": "index.js",
  "ui": {
    "title": "My Plugin",
    "route": "/plugins/my-plugin",
    "entry": "ui/index.html"
  },
  "database": {
    "file": "data.db"
  },
  "dependencies": {
    "better-sqlite3": "^11.0.0"
  }
}
```

### Plugin Types

#### 1. UI-Only Plugin
Simple plugin that adds a UI page without API endpoints.

```json
{
  "name": "hello-world",
  "version": "1.0.0",
  "description": "Simple hello world plugin",
  "ui": {
    "title": "Hello World",
    "route": "/plugins/hello-world",
    "entry": "ui/index.html"
  }
}
```

#### 2. Full Plugin (UI + API + Process)
Plugin that runs as a separate process with its own API.

```json
{
  "name": "my-service",
  "version": "1.0.0",
  "description": "Service plugin with API",
  "runtime": "process",
  "port": 9892,
  "entry": "index.js",
  "ui": {
    "title": "My Service",
    "route": "/plugins/my-service",
    "entry": "ui/index.html"
  },
  "api": {
    "basePath": "/api/plugins/my-service"
  }
}
```

### Plugin API

Plugins can expose API endpoints through the Kiosk Manager proxy:

```
/api/plugins/{plugin-name}/api/{operation}
/api/plugins/{plugin-name}/ui
/api/plugins/{plugin-name}/proxy/{path}
```

### Plugin Lifecycle

```javascript
// index.js
module.exports = {
  async onLoad(context) {
    // Initialize plugin
    // context.name, context.manifest, context.dataDirectory
  },
  
  async onUnload() {
    // Cleanup
  },
  
  async api(operation) {
    // Handle API requests
    return { data: 'response' };
  },
  
  getInfo() {
    return { status: 'running' };
  }
};
```

### Plugin Database

Each plugin gets its own SQLite database:

```javascript
const Database = require('better-sqlite3');
const db = new Database(path.join(context.dataDirectory, 'data.db'));
```

### Plugin UI

Plugin UI is served as static HTML:

```html
<!DOCTYPE html>
<html>
<head>
  <title>My Plugin</title>
</head>
<body>
  <h1>My Plugin UI</h1>
  <script>
    // Can call plugin API
    fetch('/api/plugins/my-plugin/api/status')
      .then(r => r.json())
      .then(data => console.log(data));
  </script>
</body>
</html>
```

## Repository Structure

```
Kiosk-Manager-Plugins/
├── manifest.json              # Repository metadata
├── README.md                  # This file
├── plugins/
│   ├── example-system-info/
│   │   ├── manifest.json
│   │   ├── package.json
│   │   ├── index.js
│   │   └── ui/
│   │       └── index.html
│   └── screenstage-2/
│       ├── manifest.json
│       ├── package.json
│       ├── index.js
│       └── public/
│           └── settings.html
└── releases/                  # Built plugin packages
```

## Repository Manifest Format

```json
{
  "name": "Kiosk Manager Plugin Repository",
  "description": "Official plugins for Kiosk Manager",
  "plugins": [
    {
      "name": "example-system-info",
      "version": "1.0.0",
      "description": "Example plugin showing plugin-owned UI, API, and SQLite storage",
      "author": "Kiosk Manager Team",
      "downloadUrl": "https://github.com/binarygeek119/Kiosk-Manager-Plugins/releases/download/example-system-info-v1.0.0/plugin.tar.gz",
      "repositoryUrl": "https://github.com/binarygeek119/Kiosk-Manager-Plugins"
    }
  ]
}
```

## Building Plugin Packages

To create a distributable plugin package:

```bash
cd plugins/my-plugin
tar -czf my-plugin.tar.gz .
```

Upload the `.tar.gz` file to GitHub releases and update the manifest.

## Contributing

1. Fork the repository
2. Create a new plugin in `plugins/`
3. Add entry to `manifest.json`
4. Test the plugin with Kiosk Manager
5. Submit a pull request

## Plugin Guidelines

- Use semantic versioning (MAJOR.MINOR.PATCH)
- Include comprehensive README.md
- Declare all dependencies in package.json
- Use appropriate permissions in manifest
- Handle errors gracefully
- Support plugin enable/disable
- Clean up resources on unload

## Support

- **Discord:** https://discord.gg/AEhVjqX4Af
- **GitHub Issues:** https://github.com/binarygeek119/Kiosk-Manager-Plugins/issues

## License

MIT License - see LICENSE file for details