#!/usr/bin/env python3
import json
import os
import sys

base = sys.argv[1] if len(sys.argv) > 1 else "."
repo_url = "https://github.com/binarygeek119/Kiosk-Manager-Plugins"

plugins = []
for entry in sorted(os.listdir(base)):
    plugin_dir = os.path.join(base, entry)
    manifest_path = os.path.join(plugin_dir, "manifest.json")
    if not os.path.isdir(plugin_dir) or not os.path.isfile(manifest_path):
        continue

    with open(manifest_path, "r", encoding="utf-8") as f:
        plugin_manifest = json.load(f)

    name = plugin_manifest["name"]
    version = plugin_manifest["version"]
    plugins.append({
        "name": name,
        "version": version,
        "description": plugin_manifest.get("description", ""),
        "author": plugin_manifest.get("author", ""),
        "downloadUrl": f"{repo_url}/releases/download/{name}-v{version}/plugin.tar.gz",
        "repositoryUrl": repo_url,
    })

manifest = {
    "name": "Kiosk Manager Plugin Repository",
    "description": "Official plugins for Kiosk Manager",
    "plugins": plugins,
}

with open("manifest.json", "w", encoding="utf-8") as f:
    json.dump(manifest, f, indent=2)
    f.write("\n")
print(f"Updated manifest.json with {len(plugins)} plugin(s).")
