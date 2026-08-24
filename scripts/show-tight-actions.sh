#!/usr/bin/env bash
echo "=== 关键日志（加入/错误/降级）==="
grep -E "已加入|ERROR|degraded|join verified" /tmp/meeting-logs/tight.log | tail -8
echo
echo "=== 动作执行结果（第 1~3 轮）==="
grep -E "action=.*result=" /tmp/meeting-logs/tight.log | head -6
echo
echo "=== 动作执行结果（末尾 6 轮）==="
grep -E "action=.*result=" /tmp/meeting-logs/tight.log | tail -6
