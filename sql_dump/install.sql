CREATE DATABASE IF NOT EXISTS `plugnmeet` DEFAULT CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;

USE `plugnmeet`;

CREATE TABLE IF NOT EXISTS `pnm_room_info` (
  `id` integer NOT NULL AUTO_INCREMENT,
  `room_title` varchar(255) NOT NULL DEFAULT '',
  `roomId` varchar(255) NOT NULL,
  `sid` varchar(64) NOT NULL,
  `joined_participants` bigint NOT NULL DEFAULT 0,
  `is_running` integer NOT NULL DEFAULT 0,
  `is_recording` integer NOT NULL DEFAULT 0,
  `recorder_id` varchar(36) NOT NULL DEFAULT '',
  `is_active_rtmp` integer NOT NULL DEFAULT 0,
  `rtmp_node_id` varchar(36) NOT NULL DEFAULT '',
  `webhook_url` varchar(255) NOT NULL DEFAULT '',
  `is_breakout_room` integer NOT NULL DEFAULT 0,
  `parent_room_id` varchar(255) NOT NULL DEFAULT '',
  `creation_time` bigint NOT NULL DEFAULT 0,
  `created` timestamp NOT NULL DEFAULT current_timestamp(),
  `ended` timestamp NULL DEFAULT NULL,
  `modified` timestamp NOT NULL DEFAULT current_timestamp() ON UPDATE current_timestamp(),
  PRIMARY KEY (`id`),
  UNIQUE KEY `sid` (`sid`),
  KEY `idx_room_info_room_id` (`roomId`, `is_running`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS `pnm_recordings` (
  `id` integer NOT NULL AUTO_INCREMENT,
  `record_id` varchar(64) NOT NULL,
  `room_id` varchar(255) NOT NULL,
  `room_sid` varchar(64) NOT NULL,
  `recorder_id` varchar(36) NOT NULL,
  `file_path` varchar(255) NOT NULL,
  `size` double precision NOT NULL,
  `published` integer NOT NULL DEFAULT 1,
  `metadata` JSON DEFAULT NULL,
  `creation_time` bigint NOT NULL DEFAULT 0,
  `room_creation_time` bigint NOT NULL DEFAULT 0,
  `created` timestamp NOT NULL DEFAULT current_timestamp(),
  `modified` timestamp NOT NULL DEFAULT current_timestamp() ON UPDATE current_timestamp(),
  PRIMARY KEY (`id`),
  UNIQUE KEY `idx_record_id` (`record_id`),
  KEY `idx_recordings_room_id` (`room_id`),
  FOREIGN KEY (room_sid) REFERENCES `pnm_room_info` (sid)
     ON DELETE RESTRICT
     ON UPDATE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS `pnm_room_analytics` (
  `id` integer NOT NULL AUTO_INCREMENT,
  `room_table_id` integer NOT NULL,
  `room_id` varchar(255) NOT NULL,
  `file_id` varchar(255) NOT NULL,
  `file_name` varchar(255) NOT NULL,
  `file_size` double precision NOT NULL,
  `room_creation_time` bigint NOT NULL,
  `creation_time` bigint NOT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY `idx_room_table_id` (`room_table_id`),
  KEY `idx_analytics_room_id` (`room_id`),
  UNIQUE KEY `idx_file_id` (`file_id`),
  FOREIGN KEY (room_table_id) REFERENCES `pnm_room_info` (id)
     ON DELETE RESTRICT
     ON UPDATE CASCADE
 ) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS `pnm_room_artifacts` (
  `id` integer NOT NULL AUTO_INCREMENT,
  `artifact_id` VARCHAR(64) NOT NULL,
  `room_table_id` integer NOT NULL,
  `room_id` VARCHAR(255) NOT NULL,
  `type` VARCHAR(100) NOT NULL,
  `metadata` JSON DEFAULT NULL,
  `created` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY (`id`),
  UNIQUE KEY `idx_artifact_id` (`artifact_id`),
  KEY `idx_artifacts_room_id` (`room_id`),
  KEY `idx_artifacts_type` (`type`),
  FOREIGN KEY (`room_table_id`) REFERENCES `pnm_room_info` (`id`)
    ON DELETE RESTRICT
    ON UPDATE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;
