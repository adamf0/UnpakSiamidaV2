-- Migrasi struktur: Prod unpak_sijamu (web v2) -> struktur Dev unpak_devsiamida (web v3)
-- Sumber: backup-server-unpak_devsiamida-202611171841.sql
-- Aman dijalankan ulang untuk bagian CREATE (IF NOT EXISTS) dan seed (INSERT IGNORE).
-- BACKUP DULU database prod sebelum menjalankan.

SET NAMES utf8mb4;
SET @OLD_FK = @@FOREIGN_KEY_CHECKS;
SET FOREIGN_KEY_CHECKS = 0;

-- =====================================================
-- 1. TABEL BARU (22)
-- =====================================================

-- matrix_proker
CREATE TABLE IF NOT EXISTS `matrix_proker` (
  `id` int(11) NOT NULL AUTO_INCREMENT,
  `uuid` varchar(36) DEFAULT NULL,
  `id_fakultas_unit` int(11) DEFAULT NULL,
  `id_mata_program` int(11) DEFAULT NULL,
  `id_` int(11) DEFAULT NULL,
  `created_at` timestamp NULL DEFAULT NULL,
  `updated_at` timestamp NULL DEFAULT current_timestamp(),
  `status` varchar(50) NOT NULL DEFAULT 'draft',
  `catatan_penolakan` text DEFAULT NULL,
  `status_verifikator` varchar(50) NOT NULL DEFAULT 'draft',
  `catatan_verifikator` text DEFAULT NULL,
  `status_anggaran` varchar(50) NOT NULL DEFAULT 'menunggu_verifikator',
  `catatan_anggaran` text DEFAULT NULL,
  `verified_upml_at` datetime DEFAULT NULL,
  `verified_upmf_at` datetime DEFAULT NULL,
  `verified_upms_at` datetime DEFAULT NULL,
  `pic` text DEFAULT NULL,
  `beban_yayasan` tinyint(1) NOT NULL DEFAULT 0,
  `is_batal` tinyint(1) NOT NULL DEFAULT 0,
  `catatan_batal` text DEFAULT NULL,
  `deleted_at` timestamp NULL DEFAULT NULL,
  `deleted_by` int(11) DEFAULT NULL,
  `deleted_by_name` varchar(255) DEFAULT NULL,
  `catatan_hapus` text DEFAULT NULL,
  PRIMARY KEY (`id`),
  KEY `fk_mp_mata_program` (`id_mata_program`),
  KEY `fk_mp_` (`id_`),
  KEY `idx_matrix_proker_deleted_at` (`deleted_at`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci;

-- matrix_proker_scope
CREATE TABLE IF NOT EXISTS `matrix_proker_scope` (
  `id` int(11) unsigned NOT NULL AUTO_INCREMENT,
  `uuid` char(36) NOT NULL,
  `id_matrix_proker` int(11) NOT NULL,
  `id_mata_program` int(11) DEFAULT NULL,
  `id_` int(11) DEFAULT NULL,
  `target_unpak` text DEFAULT NULL,
  `capaian_terdahulu` text DEFAULT NULL,
  `target_unit` text DEFAULT NULL,
  `output` text DEFAULT NULL,
  `outcome` text DEFAULT NULL,
  `created_at` timestamp NULL DEFAULT current_timestamp(),
  `updated_at` timestamp NULL DEFAULT current_timestamp() ON UPDATE current_timestamp(),
  PRIMARY KEY (`id`),
  UNIQUE KEY `idx_mps_uuid` (`uuid`),
  KEY `idx_mps_proker` (`id_matrix_proker`),
  KEY `idx_mps_prog` (`id_mata_program`),
  KEY `idx_mps_` (`id_`),
  CONSTRAINT `fk_mps_matrix_proker` FOREIGN KEY (`id_matrix_proker`) REFERENCES `matrix_proker` (`id`) ON DELETE CASCADE ON UPDATE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci;

-- matrix_proker_dokumen
CREATE TABLE IF NOT EXISTS `matrix_proker_dokumen` (
  `id` int(11) NOT NULL AUTO_INCREMENT,
  `uuid` char(36) DEFAULT NULL,
  `id_matrik_proker` int(11) DEFAULT NULL,
  `file` varchar(500) DEFAULT NULL,
  `jenis_dokumen` varchar(100) DEFAULT NULL,
  `status_verifikasi` varchar(100) DEFAULT 'belum_terverifikasi',
  `status_verifikasi_fakultas` varchar(50) NOT NULL DEFAULT 'belum_terverifikasi',
  `catatan_tolak_fakultas` text DEFAULT NULL,
  `status_verifikasi_admin` varchar(50) NOT NULL DEFAULT 'belum_terverifikasi',
  `catatan_tolak_admin` text DEFAULT NULL,
  `catatan` text DEFAULT NULL,
  `created_at` datetime(3) DEFAULT NULL,
  `updated_at` datetime(3) DEFAULT NULL,
  `nama_file` varchar(255) DEFAULT NULL,
  `file_url` varchar(500) DEFAULT NULL,
  `file_size` bigint(20) DEFAULT NULL,
  `file_type` varchar(100) DEFAULT NULL,
  `keterangan` text DEFAULT NULL,
  `deleted_at` datetime(3) DEFAULT NULL,
  `catatan_penolakan` text DEFAULT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY `idx_matrix_proker_dokumen_uuid` (`uuid`),
  KEY `idx_matrix_proker_dokumen_id_matrik_proker` (`id_matrik_proker`),
  KEY `idx_matrix_proker_dokumen_deleted_at` (`deleted_at`),
  CONSTRAINT `fk_mpd_matrix_proker` FOREIGN KEY (`id_matrik_proker`) REFERENCES `matrix_proker` (`id`) ON DELETE CASCADE ON UPDATE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci;

-- mata_programv2
CREATE TABLE IF NOT EXISTS `mata_programv2` (
  `id` int(11) NOT NULL AUTO_INCREMENT,
  `uuid` char(36) NOT NULL,
  `mata_program` text NOT NULL,
  `id_fakultas_unit` int(11) DEFAULT NULL,
  `id_master_tahun` int(11) DEFAULT NULL,
  `created_at` timestamp NULL DEFAULT current_timestamp(),
  `updated_at` timestamp NULL DEFAULT current_timestamp() ON UPDATE current_timestamp(),
  `deleted_at` timestamp NULL DEFAULT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY `idx_mpv2_uuid` (`uuid`),
  KEY `idx_mpv2_fu` (`id_fakultas_unit`) USING BTREE,
  KEY `idx_mpv2_tahun` (`id_master_tahun`) USING BTREE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci;

-- aktivitasv2
CREATE TABLE IF NOT EXISTS `aktivitasv2` (
  `id` int(11) NOT NULL AUTO_INCREMENT,
  `uuid` char(36) NOT NULL,
  `id_matrik_proker` int(11) DEFAULT NULL,
  `id_fakultas_unit` bigint(20) unsigned DEFAULT NULL,
  `aktivitas` text NOT NULL,
  `PIC` text NOT NULL,
  `capaian` text NOT NULL,
  `masalah` text NOT NULL,
  `pemecahan_masalah` text NOT NULL,
  `created_at` timestamp NULL DEFAULT NULL,
  `updated_at` timestamp NULL DEFAULT current_timestamp(),
  `realisasi` double DEFAULT NULL,
  `catatan_revisi_anggaran` text DEFAULT NULL,
  `pencairan` double DEFAULT NULL,
  `catatan_penolakan` text DEFAULT NULL,
  `status_upml` varchar(50) DEFAULT 'menunggu',
  `status_upmf` varchar(50) DEFAULT 'menunggu',
  `status_upms` varchar(50) DEFAULT 'menunggu',
  `catatan_tolak_upml` text DEFAULT NULL,
  `catatan_tolak_upmf` text DEFAULT NULL,
  `catatan_tolak_upms` text DEFAULT NULL,
  `status` varchar(50) DEFAULT 'draft',
  `status_anggaran` varchar(50) DEFAULT 'menunggu_verifikator',
  `catatan_anggaran` text DEFAULT NULL,
  `status_lpm` varchar(50) DEFAULT 'menunggu',
  `catatan_tolak_lpm` text DEFAULT NULL,
  `is_batal` tinyint(1) NOT NULL DEFAULT 0,
  `catatan_batal` text DEFAULT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY `idx_aktivitasv2_uuid` (`uuid`),
  KEY `fk_akt_matrix_proker` (`id_matrik_proker`),
  CONSTRAINT `fk_akt_matrix_proker` FOREIGN KEY (`id_matrik_proker`) REFERENCES `matrix_proker` (`id`) ON DELETE CASCADE ON UPDATE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci;

-- aktivitasv2_rab
CREATE TABLE IF NOT EXISTS `aktivitasv2_rab` (
  `id` int(11) unsigned NOT NULL AUTO_INCREMENT,
  `uuid` char(36) NOT NULL,
  `id_aktivitasv2` int(11) NOT NULL,
  `no_akun` varchar(50) DEFAULT NULL,
  `nama_akun` text DEFAULT NULL,
  `kategori` varchar(255) DEFAULT NULL,
  `rincian` text DEFAULT NULL,
  `keterangan` text DEFAULT NULL,
  `qty_satuan` double NOT NULL DEFAULT 1,
  `qty_paket` double NOT NULL DEFAULT 1,
  `sbu` double NOT NULL DEFAULT 0,
  `total` double NOT NULL DEFAULT 0,
  `created_at` timestamp NULL DEFAULT current_timestamp(),
  `updated_at` timestamp NULL DEFAULT current_timestamp() ON UPDATE current_timestamp(),
  PRIMARY KEY (`id`),
  UNIQUE KEY `idx_aktivitasv2_rab_uuid` (`uuid`),
  KEY `idx_aktivitasv2_rab_act_id` (`id_aktivitasv2`),
  CONSTRAINT `fk_rab_aktivitasv2` FOREIGN KEY (`id_aktivitasv2`) REFERENCES `aktivitasv2` (`id`) ON DELETE CASCADE ON UPDATE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

-- aktivitasv2_timeline
CREATE TABLE IF NOT EXISTS `aktivitasv2_timeline` (
  `id` int(11) NOT NULL AUTO_INCREMENT,
  `uuid` varchar(36) DEFAULT NULL,
  `id_aktivitasv2` int(11) DEFAULT NULL,
  `tanggal_rk_awal` date DEFAULT NULL,
  `tanggal_rk_akhir` date DEFAULT NULL,
  `tanggal_r_awal` date DEFAULT NULL,
  `tanggal_r_akhir` date DEFAULT NULL,
  `created_at` datetime(3) DEFAULT NULL,
  `updated_at` datetime(3) DEFAULT NULL,
  `no_aktivitas` int(11) NOT NULL DEFAULT 1,
  `nama_aktivitas` varchar(500) DEFAULT NULL,
  `pic` varchar(255) DEFAULT NULL,
  `titik_kontrol` text DEFAULT NULL,
  `jadwal_rk` text DEFAULT NULL,
  `jadwal_r` text DEFAULT NULL,
  `capaian` text DEFAULT NULL,
  `masalah` text DEFAULT NULL,
  `pemecahan_masalah` text DEFAULT NULL,
  `status` varchar(50) DEFAULT 'Belum Terlaksana',
  `anggaran` double DEFAULT 0,
  `rab` longtext DEFAULT NULL,
  PRIMARY KEY (`id`),
  KEY `fk_tl_aktivitasv2` (`id_aktivitasv2`),
  CONSTRAINT `fk_tl_aktivitasv2` FOREIGN KEY (`id_aktivitasv2`) REFERENCES `aktivitasv2` (`id`) ON DELETE CASCADE ON UPDATE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci;

-- aktivitasv2_timeline_file
CREATE TABLE IF NOT EXISTS `aktivitasv2_timeline_file` (
  `id` int(11) NOT NULL AUTO_INCREMENT,
  `uuid` varchar(36) DEFAULT NULL,
  `id_aktivitasv2_timeline` int(11) DEFAULT NULL,
  `file` text NOT NULL,
  `created_at` timestamp NULL DEFAULT NULL,
  `updated_at` timestamp NULL DEFAULT current_timestamp(),
  `id_aktivitasv2` int(11) DEFAULT NULL,
  `nama_file` varchar(255) DEFAULT NULL,
  `file_url` varchar(500) DEFAULT NULL,
  `file_size` bigint(20) NOT NULL DEFAULT 0,
  `file_type` varchar(100) DEFAULT NULL,
  `keterangan` text DEFAULT NULL,
  PRIMARY KEY (`id`),
  KEY `fk_tlf_timeline` (`id_aktivitasv2_timeline`),
  KEY `fk_tlf_aktivitasv2` (`id_aktivitasv2`),
  CONSTRAINT `fk_tlf_aktivitasv2` FOREIGN KEY (`id_aktivitasv2`) REFERENCES `aktivitasv2` (`id`) ON DELETE CASCADE ON UPDATE CASCADE,
  CONSTRAINT `fk_tlf_timeline` FOREIGN KEY (`id_aktivitasv2_timeline`) REFERENCES `aktivitasv2_timeline` (`id`) ON DELETE CASCADE ON UPDATE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci;

-- jadwal_proker_v3
CREATE TABLE IF NOT EXISTS `jadwal_proker_v3` (
  `id` bigint(20) unsigned NOT NULL AUTO_INCREMENT,
  `uuid` char(36) DEFAULT NULL,
  `tahun` varchar(10) NOT NULL,
  `tanggal_mulai` date NOT NULL,
  `tanggal_akhir` date NOT NULL,
  `created_at` datetime(3) DEFAULT NULL,
  `updated_at` datetime(3) DEFAULT NULL,
  `id_fakultas_unit` bigint(20) DEFAULT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY `idx_jadwal_proker_v3_uuid` (`uuid`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci;

-- pagu_anggaran
CREATE TABLE IF NOT EXISTS `pagu_anggaran` (
  `id` int(11) NOT NULL AUTO_INCREMENT,
  `id_fakultas_unit` int(11) DEFAULT NULL,
  `fakultas_unit` varchar(100) DEFAULT NULL,
  `tahun` varchar(10) NOT NULL,
  `pagu` double NOT NULL DEFAULT 0,
  `created_at` timestamp NULL DEFAULT current_timestamp(),
  `updated_at` timestamp NULL DEFAULT current_timestamp() ON UPDATE current_timestamp(),
  PRIMARY KEY (`id`),
  KEY `idx_pagu_unit_tahun` (`id_fakultas_unit`,`tahun`),
  KEY `idx_pagu_tahun` (`tahun`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci;

-- history_state
CREATE TABLE IF NOT EXISTS `history_state` (
  `id` int(11) NOT NULL AUTO_INCREMENT,
  `uuid` varchar(36) NOT NULL,
  `id_matrik_proker` int(11) NOT NULL,
  `from_state` varchar(50) NOT NULL,
  `to_state` varchar(50) NOT NULL,
  `role` varchar(50) NOT NULL,
  `action` varchar(50) NOT NULL,
  `actor_id` int(11) DEFAULT NULL,
  `actor_name` varchar(255) DEFAULT NULL,
  `actor_username` varchar(100) DEFAULT NULL,
  `catatan` text DEFAULT NULL,
  `created_at` timestamp NOT NULL DEFAULT current_timestamp(),
  `entity_type` varchar(50) DEFAULT 'proker',
  `entity_uuid` varchar(36) DEFAULT NULL,
  `id_aktivitas` int(11) DEFAULT NULL,
  `user_id` int(11) DEFAULT NULL,
  `user_name` varchar(255) DEFAULT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY `uuid` (`uuid`),
  KEY `idx_hs_matrik` (`id_matrik_proker`),
  KEY `idx_hs_created_at` (`created_at`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci;

-- _renstra_iku
CREATE TABLE IF NOT EXISTS `_renstra_iku` (
  `id` bigint(20) unsigned NOT NULL AUTO_INCREMENT,
  `id__renstra` int(11) NOT NULL,
  `id_iku` bigint(20) unsigned NOT NULL,
  `created_at` datetime DEFAULT current_timestamp(),
  `updated_at` datetime DEFAULT current_timestamp() ON UPDATE current_timestamp(),
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk__iku` (`id__renstra`,`id_iku`),
  KEY `idx_id__renstra` (`id__renstra`),
  KEY `idx_id_iku` (`id_iku`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

-- risk_levels
CREATE TABLE IF NOT EXISTS `risk_levels` (
  `id` int(11) NOT NULL AUTO_INCREMENT,
  `kode` enum('R','M','T','E') NOT NULL,
  `nama_level` varchar(50) NOT NULL,
  `warna_badge` varchar(20) DEFAULT NULL,
  `keterangan` varchar(255) DEFAULT NULL,
  `min_skor` int(11) DEFAULT 1,
  `max_skor` int(11) DEFAULT 25,
  PRIMARY KEY (`id`),
  UNIQUE KEY `kode` (`kode`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

-- risk_categories
CREATE TABLE IF NOT EXISTS `risk_categories` (
  `id` int(11) NOT NULL AUTO_INCREMENT,
  `nama` varchar(100) NOT NULL,
  `deskripsi` varchar(255) DEFAULT NULL,
  `created_at` datetime DEFAULT current_timestamp(),
  `updated_at` datetime DEFAULT current_timestamp() ON UPDATE current_timestamp(),
  PRIMARY KEY (`id`),
  UNIQUE KEY `nama` (`nama`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

-- risk_criteria
CREATE TABLE IF NOT EXISTS `risk_criteria` (
  `id` int(11) NOT NULL AUTO_INCREMENT,
  `tipe` enum('KEMUNGKINAN','DAMPAK') NOT NULL,
  `skor` tinyint(4) NOT NULL CHECK (`skor` between 1 and 5),
  `label` varchar(100) NOT NULL,
  `deskripsi` text NOT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_tipe_skor` (`tipe`,`skor`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

-- risk_statuses
CREATE TABLE IF NOT EXISTS `risk_statuses` (
  `id` int(11) NOT NULL AUTO_INCREMENT,
  `nama` varchar(50) NOT NULL,
  `deskripsi` varchar(255) DEFAULT NULL,
  `urutan` int(11) DEFAULT 0,
  `created_at` datetime DEFAULT current_timestamp(),
  `updated_at` datetime DEFAULT current_timestamp() ON UPDATE current_timestamp(),
  PRIMARY KEY (`id`),
  UNIQUE KEY `nama` (`nama`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

-- risk_assessments
CREATE TABLE IF NOT EXISTS `risk_assessments` (
  `id` bigint(20) NOT NULL AUTO_INCREMENT,
  `uuid` char(36) DEFAULT NULL,
  `id_fakultas_unit` bigint(20) DEFAULT NULL,
  `id_mata_program` int(11) NOT NULL,
  `isu_internal_eksternal` text NOT NULL COMMENT 'Internal/External Issue',
  `deskripsi_risiko` text NOT NULL COMMENT 'Pernyataan potensi risiko',
  `kemungkinan_awal` tinyint(4) NOT NULL CHECK (`kemungkinan_awal` between 1 and 5),
  `dampak_awal` tinyint(4) NOT NULL CHECK (`dampak_awal` between 1 and 5),
  `total_skor_awal` smallint(6) GENERATED ALWAYS AS (`kemungkinan_awal` * `dampak_awal`) STORED,
  `tingkat_risiko_awal` enum('R','M','T') NOT NULL,
  `tindakan_mitigasi` text NOT NULL COMMENT 'Tindakan untuk mengatasi risiko',
  `peluang` text DEFAULT NULL COMMENT 'Positive opportunity yang timbul',
  `kenyataan_residu` text DEFAULT NULL COMMENT 'Kenyataan yang terjadi / evaluasi residu',
  `kemungkinan_residu` tinyint(4) DEFAULT NULL CHECK (`kemungkinan_residu` between 1 and 5),
  `dampak_residu` tinyint(4) DEFAULT NULL CHECK (`dampak_residu` between 1 and 5),
  `total_skor_residu` smallint(6) GENERATED ALWAYS AS (case when `kemungkinan_residu` is not null and `dampak_residu` is not null then `kemungkinan_residu` * `dampak_residu` else NULL end) STORED,
  `tingkat_risiko_residu` enum('R','M','T') DEFAULT NULL,
  `rencana_tindak_lanjut` text DEFAULT NULL COMMENT 'Follow-up actions / RTL',
  `created_at` datetime(3) DEFAULT NULL,
  `updated_at` datetime(3) DEFAULT NULL,
  `id_master_tahun` bigint(20) DEFAULT NULL,
  `tahun` varchar(10) DEFAULT NULL,
  `kode_risiko` varchar(50) DEFAULT NULL,
  `kategori` varchar(100) DEFAULT NULL,
  `pernyataan_risiko` text DEFAULT NULL,
  `penyebab` text DEFAULT NULL,
  `dampak` text DEFAULT NULL,
  `kemungkinan` bigint(20) DEFAULT NULL,
  `keparahan` bigint(20) DEFAULT NULL,
  `tingkat_risiko` bigint(20) DEFAULT NULL,
  `level_risiko` varchar(50) DEFAULT NULL,
  `rencana_mitigasi` text DEFAULT NULL,
  `pengendalian` text DEFAULT NULL,
  `penanggung_jawab` varchar(255) DEFAULT NULL,
  `target_waktu` varchar(100) DEFAULT NULL,
  `status` varchar(50) DEFAULT 'Identifikasi',
  PRIMARY KEY (`id`),
  UNIQUE KEY `idx_risk_assessments_uuid` (`uuid`),
  KEY `idx_tingkat_awal` (`tingkat_risiko_awal`),
  KEY `idx_tingkat_residu` (`tingkat_risiko_residu`),
  CONSTRAINT `risk_assessments_ibfk_1` FOREIGN KEY (`tingkat_risiko_awal`) REFERENCES `risk_levels` (`kode`),
  CONSTRAINT `risk_assessments_ibfk_2` FOREIGN KEY (`tingkat_risiko_residu`) REFERENCES `risk_levels` (`kode`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

-- swot
CREATE TABLE IF NOT EXISTS `swot` (
  `id` int(11) NOT NULL AUTO_INCREMENT,
  `uuid` char(36) DEFAULT NULL,
  `id_fakultas_unit` bigint(20) DEFAULT NULL,
  `id_tahun` int(11) DEFAULT NULL,
  `kekuatan` text DEFAULT NULL,
  `kelemahan` text DEFAULT NULL,
  `peluang` text DEFAULT NULL,
  `tantangan` text DEFAULT NULL,
  `created_at` datetime(3) DEFAULT NULL,
  `updated_at` datetime(3) DEFAULT NULL,
  `id_master_tahun` bigint(20) DEFAULT NULL,
  `tahun` varchar(10) DEFAULT NULL,
  `kategori` varchar(50) NOT NULL,
  `faktor` varchar(255) DEFAULT NULL,
  `deskripsi` text DEFAULT NULL,
  `strategi` text DEFAULT NULL,
  `bobot` decimal(5,2) DEFAULT NULL,
  `rating` bigint(20) DEFAULT NULL,
  `skor` decimal(5,2) DEFAULT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY `idx_swot_uuid` (`uuid`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci;

-- usersv3
CREATE TABLE IF NOT EXISTS `usersv3` (
  `id` bigint(20) unsigned NOT NULL AUTO_INCREMENT,
  `uuid` char(36) DEFAULT NULL,
  `nidn_username` varchar(255) NOT NULL,
  `password` varchar(255) NOT NULL,
  `name` varchar(255) NOT NULL,
  `email` varchar(255) DEFAULT NULL,
  `level` varchar(20) DEFAULT 'user',
  `id_user_merge` int(10) unsigned DEFAULT NULL,
  `foto` text DEFAULT NULL,
  `email_verified_at` timestamp NULL DEFAULT NULL,
  `remember_token` varchar(100) DEFAULT NULL,
  `reset_password` int(11) DEFAULT 0,
  `created_at` timestamp NULL DEFAULT NULL,
  `updated_at` timestamp NULL DEFAULT NULL,
  PRIMARY KEY (`id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

-- userv3_abac
CREATE TABLE IF NOT EXISTS `userv3_abac` (
  `id` int(10) unsigned NOT NULL AUTO_INCREMENT,
  `uuid` char(36) NOT NULL,
  `id_user` int(10) unsigned NOT NULL,
  `tahun` varchar(10) NOT NULL,
  `id_fakultas_unit` int(10) unsigned DEFAULT NULL,
  `role` varchar(50) DEFAULT NULL,
  `status` varchar(20) NOT NULL DEFAULT 'active',
  `created_at` timestamp NULL DEFAULT current_timestamp(),
  `updated_at` timestamp NULL DEFAULT current_timestamp() ON UPDATE current_timestamp(),
  PRIMARY KEY (`id`),
  UNIQUE KEY `uuid` (`uuid`),
  KEY `idx_user_abac_user` (`id_user`),
  KEY `idx_user_abac_tahun` (`tahun`),
  KEY `idx_user_abac_fu` (`id_fakultas_unit`),
  KEY `idx_user_abac_status` (`status`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

-- app_settings
CREATE TABLE IF NOT EXISTS `app_settings` (
  `id` bigint(20) unsigned NOT NULL AUTO_INCREMENT,
  `setting_key` varchar(100) NOT NULL,
  `setting_value` text DEFAULT NULL,
  `updated_by` int(11) DEFAULT NULL,
  `created_at` timestamp NULL DEFAULT current_timestamp(),
  `updated_at` timestamp NULL DEFAULT current_timestamp() ON UPDATE current_timestamp(),
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_app_settings_key` (`setting_key`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

-- outbox_messages
CREATE TABLE IF NOT EXISTS `outbox_messages` (
  `id` char(36) NOT NULL,
  `type` varchar(255) NOT NULL,
  `payload` longtext CHARACTER SET utf8mb4 COLLATE utf8mb4_bin NOT NULL,
  `occurred_on_utc` datetime(6) NOT NULL,
  `processed_at` datetime(6) DEFAULT NULL,
  `error` text DEFAULT NULL,
  `created_at` datetime(6) NOT NULL DEFAULT current_timestamp(6),
  PRIMARY KEY (`id`),
  KEY `idx_outbox_unprocessed` (`processed_at`) USING BTREE,
  CONSTRAINT `payload` CHECK (NULL)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci;

-- =====================================================
-- 2. uuid varchar(36) -> char(36) (16 tabel)
-- =====================================================
ALTER TABLE `aktivitas` MODIFY `uuid` char(36) DEFAULT NULL;
ALTER TABLE `berita_acara` MODIFY `uuid` char(36) DEFAULT NULL;
ALTER TABLE `dokumen_realisasi_proker` MODIFY `uuid` char(36) DEFAULT NULL;
ALTER TABLE `dokumen_tambahan` MODIFY `uuid` char(36) DEFAULT NULL;
ALTER TABLE `jadwal_proker` MODIFY `uuid` char(36) DEFAULT NULL;
ALTER TABLE `jenis_file_renstra` MODIFY `uuid` char(36) DEFAULT NULL;
ALTER TABLE `kts_renstra` MODIFY `uuid` char(36) DEFAULT NULL;
ALTER TABLE `master__renstra` MODIFY `uuid` char(36) DEFAULT NULL;
ALTER TABLE `master_standar_renstra` MODIFY `uuid` char(36) DEFAULT NULL;
ALTER TABLE `master_tahun` MODIFY `uuid` char(36) DEFAULT NULL;
ALTER TABLE `mata_program` MODIFY `uuid` char(36) DEFAULT NULL;
ALTER TABLE `renstra` MODIFY `uuid` char(36) DEFAULT NULL;
ALTER TABLE `renstra_nilai` MODIFY `uuid` char(36) DEFAULT NULL;
ALTER TABLE `template_dokumen_tambahan` MODIFY `uuid` char(36) DEFAULT NULL;
ALTER TABLE `template_renstra` MODIFY `uuid` char(36) DEFAULT NULL;

-- users: uuid, level enum -> varchar(100), id_user_merge dipindah setelah fakultas_unit
ALTER TABLE `users`
  MODIFY `uuid` char(36) DEFAULT NULL,
  MODIFY `level` varchar(100) NOT NULL DEFAULT 'user',
  MODIFY `id_user_merge` int(10) unsigned DEFAULT NULL AFTER `fakultas_unit`;

-- =====================================================
-- 3. DATA MASTER RISIKO (lookup; risk_assessments FK ke risk_levels.kode)
-- =====================================================
INSERT IGNORE INTO `risk_levels` VALUES (1,'R','Rendah','#10b981','Skor 1 - 4 (Risiko Rendah / Terkendali)',1,4),(2,'M','Menengah','#f59e0b','Skor 5 - 14 (Risiko Menengah)',5,14),(3,'T','Tinggi','#e11d48','Skor 15 - 25 (Risiko Tinggi)',15,25),(4,'E','Ekstrem','#e11d48','Skor 17 - 25 (Perlu tindakan segera pimpinan)',17,25);
INSERT IGNORE INTO `risk_categories` VALUES (1,'Akademik & Kurikulum',NULL,'2026-10-11 12:20:45','2026-10-11 12:20:45'),(2,'Operasional & Tata Kelola',NULL,'2026-10-11 12:20:45','2026-10-11 12:20:45'),(3,'Finansial & Anggaran',NULL,'2026-10-11 12:20:45','2026-10-11 12:20:45'),(4,'SDM & Ketenagaan',NULL,'2026-10-11 12:20:45','2026-10-11 12:20:45'),(5,'Sarana, Prasarana & IT',NULL,'2026-10-11 12:20:45','2026-10-11 12:20:45'),(6,'Kepatuhan & Regulasi',NULL,'2026-10-11 12:20:45','2026-10-11 12:20:45'),(7,'Reputasi & Kerjasama',NULL,'2026-10-11 12:20:45','2026-10-11 12:20:45'),(8,'Penelitian & PkM',NULL,'2026-10-11 12:20:45','2026-10-11 12:20:45');
INSERT IGNORE INTO `risk_criteria` VALUES (1,'KEMUNGKINAN',1,'Sangat tidak mungkin','Hampir mustahil'),(2,'KEMUNGKINAN',2,'Kecil kemungkinan','Kecil kemungkinan, tapi tidak mustahil'),(3,'KEMUNGKINAN',3,'Kemungkinan terjadi','Kemungkinan terjadi'),(4,'KEMUNGKINAN',4,'Kemungkinan sering terjadi','Kemungkinan sering terjadi'),(5,'KEMUNGKINAN',5,'Hampir pasti terjadi','Hampir pasti terjadi / sangat sering'),(6,'DAMPAK',1,'Tidak signifikan / Sangat ringan','Tidak ada yang dirugikan, kerugian material kecil, dampak dapat ditangani pada tahap kegiatan rutin'),(7,'DAMPAK',2,'Sangat kecil / Ringan','Sangat kecil / kerugian waktu kecil, berdampak pada efektifitas proses'),(8,'DAMPAK',3,'Sedang','Tambah waktu proses perbaikan, kerugian administratif dan waktu proses cukup besar'),(9,'DAMPAK',4,'Tinggi / Berat','Proses ulang, kerugian waktu dan material besar pada perusahaan'),(10,'DAMPAK',5,'Sangat tinggi / Kritis','Kerugian material sangat besar, berpengaruh pada perusahaan');
INSERT IGNORE INTO `risk_statuses` VALUES (1,'Identifikasi','Tahap awal identifikasi risiko baru',1,'2026-10-11 12:20:45','2026-10-11 12:20:45'),(2,'Rencana Mitigasi','Perumusan rencana penanganan & mitigasi risiko',2,'2026-10-11 12:20:45','2026-10-11 12:20:45'),(3,'Proses Mitigasi','Pelaksanaan tindakan mitigasi sedang berjalan',3,'2026-10-11 12:20:45','2026-10-11 12:20:45'),(4,'Selesai / Terkendali','Risiko telah ditangani dan berada pada batas aman',4,'2026-10-11 12:20:45','2026-10-11 12:20:45');

SET FOREIGN_KEY_CHECKS = @OLD_FK;
