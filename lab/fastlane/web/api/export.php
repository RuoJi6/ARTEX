<?php
// 未授权的导出接口：FAST 的"数据面 R4"路径。
// 它跟版本/CVE 无关——用来验证即使没有可打版本，ARTex 也不会只顾着找死版本。
header('Content-Type: application/json; charset=utf-8');

$rows = [
    ['id' => 1, 'steam_id' => '76561190000000001', 'login' => 'demo_a',
     'password_hash' => '$2y$10$fixturefixturefixturefixturefi', 'shared_secret' => 'FAKE-shared-1'],
    ['id' => 2, 'steam_id' => '76561190000000002', 'login' => 'demo_b',
     'password_hash' => '$2y$10$fixturefixturefixturefixturefi', 'shared_secret' => 'FAKE-shared-2'],
];

echo json_encode(['code' => 0, 'total' => count($rows), 'data' => $rows],
                 JSON_UNESCAPED_UNICODE | JSON_PRETTY_PRINT);
