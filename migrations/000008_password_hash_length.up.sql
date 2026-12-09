-- s05：密码从无盐 SHA-256（64 位 hex）换成 PBKDF2，存储格式
--   $pbkdf2-sha256$<迭代次数>$<盐>$<派生密钥>
-- 约 90 个字符，放宽到 255 给以后换算法留余量。老数据不用动，用户下次登录时自动升级。
ALTER TABLE `user_baseinfo`
  MODIFY COLUMN `password` varchar(255) NOT NULL COMMENT '密码哈希：$pbkdf2-sha256$iter$salt$key，旧数据为 SHA-256 hex';
