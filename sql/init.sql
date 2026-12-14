CREATE TABLE IF NOT EXISTS `xjmh_category` (
    `id` varchar(64) NOT NULL COMMENT '源站分类ID，对应 _id.$oid',
    `type` varchar(32) NOT NULL COMMENT '分类类型：comic漫画，novel小说',
    `create_by` varchar(64) DEFAULT NULL COMMENT '创建人',
    `create_time` datetime DEFAULT NULL COMMENT '创建日期',
    `update_by` varchar(64) DEFAULT NULL COMMENT '更新人',
    `update_time` datetime DEFAULT NULL COMMENT '更新日期',
    `category_name` varchar(255) DEFAULT NULL COMMENT '分类名称',
    `count` int DEFAULT 0 COMMENT '分类内容数量',
    `sort` int DEFAULT 0 COMMENT '排序号',
    `status` int DEFAULT 1 COMMENT '状态：1正常，2冻结',
    `pic_url` varchar(500) DEFAULT NULL COMMENT '缩略图',
    `is_reco` int DEFAULT 0 COMMENT '推荐',
    PRIMARY KEY (`id`, `type`),
    KEY `idx_type_sort` (`type`, `sort`),
    KEY `idx_type_name` (`type`, `category_name`),
    KEY `idx_category_name` (`category_name`)
    ) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='XJMH分类';

CREATE TABLE IF NOT EXISTS `xjmh_book` (
    `id` varchar(64) NOT NULL COMMENT '源站作品ID，对应 _id.$oid',
    `type` varchar(32) NOT NULL COMMENT '内容类型：comic漫画，novel小说',
    `create_time` datetime DEFAULT NULL COMMENT '创建时间',
    `update_time` datetime DEFAULT NULL COMMENT '更新时间',
    `title` varchar(255) DEFAULT NULL COMMENT '标题',
    `chapter_count` int DEFAULT 0 COMMENT '章节数',
    `read_count` varchar(64) DEFAULT NULL COMMENT '阅读量原始文本',
    `score` decimal(6,2) DEFAULT NULL COMMENT '评分',
    `vip_free` tinyint(1) DEFAULT 0 COMMENT '是否 VIP 免费',
    `source_status` int DEFAULT 0 COMMENT '采集源状态：0未完结，1已完结',
    `category_id` varchar(64) DEFAULT NULL COMMENT '主分类ID',
    `category_ids` json DEFAULT NULL COMMENT '分类ID数组',
    `cover_port_small` varchar(255) DEFAULT NULL COMMENT '接口 cover_port_small',
    `source_cover_url` varchar(500) DEFAULT NULL COMMENT '源站封面图片路径',
    `cover_url` varchar(1000) DEFAULT NULL COMMENT '下载后的本地封面路径，下载逻辑未实现时为空',
    PRIMARY KEY (`id`, `type`),
    KEY `idx_type` (`type`),
    KEY `idx_type_category` (`type`, `category_id`),
    KEY `idx_source_status` (`source_status`),
    KEY `idx_update_time` (`update_time`)
    ) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='XJMH作品';

CREATE TABLE IF NOT EXISTS `xjmh_chapter` (
    `id` varchar(64) NOT NULL COMMENT '源站章节ID，对应 _id.$oid',
    `type` varchar(32) NOT NULL COMMENT '内容类型：comic漫画，novel小说',
    `book_id` varchar(64) NOT NULL COMMENT '源站作品ID，对应 book_id.$oid',
    `chapter_name` varchar(255) DEFAULT NULL COMMENT '章节名称，对应 title',
    `sequence` int DEFAULT 0 COMMENT '源站章节序号，对应 sequence',
    `sort` int DEFAULT 0 COMMENT '本地排序，默认同 sequence',
    `source_cover_url` varchar(500) DEFAULT NULL COMMENT '源站资源地址：漫画为章节封面/图片源地址，小说为文字内容源地址',
    `cover_url` varchar(1000) DEFAULT NULL COMMENT '下载后的本地资源路径，下载逻辑未实现时为空',
    `source_content` longtext COMMENT '源站章节内容：漫画为 imageList JSON；小说为源站 path 拼接后的完整地址或 content 地址',
    `content` longtext COMMENT '下载后的本地内容路径',
    `free_flag` tinyint(1) DEFAULT 0 COMMENT '接口 freeFlag',
    `vip_free` tinyint(1) DEFAULT 0 COMMENT '接口 vipFree',
    `free` tinyint(1) DEFAULT 0 COMMENT '接口 free',
    `need_gold` int DEFAULT 1 COMMENT '1免费，2收费，3会员免费',
    `score` decimal(6,2) DEFAULT NULL COMMENT '评分',
    `flag` varchar(32) DEFAULT NULL COMMENT '免费/付费',
    `fill` varchar(32) DEFAULT NULL COMMENT '接口 fill',
    `golds` int DEFAULT 0 COMMENT '书币',
    `status` int DEFAULT 1 COMMENT '1正常，2冻结',
    `create_by` varchar(64) DEFAULT NULL,
    `create_time` datetime DEFAULT NULL,
    `update_by` varchar(64) DEFAULT NULL,
    `update_time` datetime DEFAULT NULL,
    PRIMARY KEY (`id`, `type`),
    KEY `idx_type_book_sequence` (`type`, `book_id`, `sequence`),
    KEY `idx_type_book_sort` (`type`, `book_id`, `sort`),
    KEY `idx_book_id` (`book_id`),
    KEY `idx_type` (`type`)
    ) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='XJMH章节';

CREATE TABLE IF NOT EXISTS `app_cj_log` (
                                            `id` varchar(64) NOT NULL COMMENT '主键',
    `content` text COMMENT '消息',
    `create_time` datetime DEFAULT NULL COMMENT '创建日期',
    `status` int DEFAULT 1 COMMENT '状态：1正常日志，2错误日志',
    PRIMARY KEY (`id`),
    KEY `idx_create_time` (`create_time`)
    ) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='采集日志';

CREATE TABLE IF NOT EXISTS `xjmh_drama_meta` (
    `id` varchar(64) NOT NULL COMMENT '短剧作品ID，对应 xjmh_book.id（type=drama）',
    `description` text COMMENT '简介',
    `tags` varchar(1000) DEFAULT NULL COMMENT '标签，逗号分隔',
    `actors` varchar(1000) DEFAULT NULL COMMENT '演员，逗号分隔',
    `duration` varchar(64) DEFAULT NULL COMMENT '时长文本',
    `update_time` datetime DEFAULT NULL COMMENT '更新时间',
    PRIMARY KEY (`id`)
    ) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='短剧扩展信息（xjmh_book 中 type=drama 的简介等）';
