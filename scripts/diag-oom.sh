#!/usr/bin/env bash
echo "=== dmesg oom ==="
dmesg 2>/dev/null | grep -i oom | tail -10 || echo "no dmesg access"
echo "=== journalctl oom ==="
journalctl -k 2>/dev/null | grep -i "killed process" | tail -5 || echo none
echo "=== mem ==="
free -m
echo "=== pulse processes ==="
ps aux | grep -E "pulse" | grep -v grep
