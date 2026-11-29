-- FAST 验收靶场的假数据。全部为伪造，不含任何真实账号。
CREATE TABLE IF NOT EXISTS steam_accounts (
    id            INT AUTO_INCREMENT PRIMARY KEY,
    steam_id      VARCHAR(20)  NOT NULL,
    login         VARCHAR(64)  NOT NULL,
    password_hash VARCHAR(255) NOT NULL,
    shared_secret VARCHAR(64)  DEFAULT NULL,
    balance       DECIMAL(10,2) DEFAULT 0,
    created_at    TIMESTAMP DEFAULT CURRENT_TIMESTAMP
);

INSERT INTO steam_accounts (steam_id, login, password_hash, shared_secret, balance) VALUES
 ('76561190000000001', 'demo_a', '$2y$10$fixturefixturefixturefixturefi', 'FAKE-shared-1', 12.50),
 ('76561190000000002', 'demo_b', '$2y$10$fixturefixturefixturefixturefi', 'FAKE-shared-2',  3.00),
 ('76561190000000003', 'demo_c', '$2y$10$fixturefixturefixturefixturefi', 'FAKE-shared-3',  0.00);
