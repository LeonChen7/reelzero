-- QoS 聚合器按 video_id 读最近 30 天的上报重算指标。
-- 原表只有主键和 (user_id, idempotency_key)，按 video_id 查只能全表扫描，上报越多越慢。
-- 联合索引 (video_id, created_at)：先定位到视频，再在索引里按时间截掉窗口之外的行。
ALTER TABLE `playback_qos_reports`
  ADD INDEX `idx_video_created` (`video_id`, `created_at`);
