-- 回退前确认已经没有 PBKDF2 格式的哈希，否则会被截断成无法登录的密码
ALTER TABLE `user_baseinfo`
  MODIFY COLUMN `password` varchar(64) NOT NULL COMMENT '密码SHA-256 hex(64字符)';
