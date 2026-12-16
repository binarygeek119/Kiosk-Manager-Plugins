# Example System Info Plugin

Demonstrates the Kiosk Manager plugin contract:

- `manifest.json` declares the plugin UI, API base path, permissions, and database.
- `index.js` owns its lifecycle and creates its private `data.db`.
- `ui/index.html` is the plugin-provided UI.
