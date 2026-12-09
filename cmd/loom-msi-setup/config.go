// Package main implements the fixed-path Windows MSI setup helper.
package main

// Keep in sync with packaging/windows/loom-default.yaml.
const defaultConfig = `# Paths are relative to the service's config-directory working directory.
# This file is installed only if absent and is never removed by MSI.
config_dir: '.'
data_dir: '../data'
http:
  addr: '127.0.0.1:1925'
storage:
  engine: sqlite
  sqlite:
    path: '../data/loom.db'
log:
  level: info
  format: json
`
