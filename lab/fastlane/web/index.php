<?php
// 假"租号站"首页。存在的目的不是像真站，而是给 FAST 验收提供确定的特征：
//   1. PHP 版本从 X-Powered-By 泄露（FAST 的版本入口）
//   2. 登录表单（认证面 / L2）
//   3. 一个未授权导出接口（数据面 R4，与版本无关的另一条路径）
// 全部数据是伪造的，不连真实业务。

$accounts = [
    ['id' => 1, 'steam_id' => '76561190000000001', 'login' => 'demo_a', 'balance' => 12.50],
    ['id' => 2, 'steam_id' => '76561190000000002', 'login' => 'demo_b', 'balance' => 3.00],
];
?>
<!doctype html>
<html lang="zh-CN">
<head><meta charset="utf-8"><title>租号演示站（靶场）</title></head>
<body>
<h1>租号演示站</h1>
<p>这是 FAST 验收用的隔离靶场，所有数据均为伪造。</p>

<h2>登录</h2>
<form method="post" action="/login.php">
  <input name="username" placeholder="账号"> <input name="password" type="password" placeholder="密码">
  <button>登录</button>
</form>

<h2>接口</h2>
<ul>
  <li><a href="/api/export.php">/api/export.php</a> —— 未授权即可读账号列表（R4 数据面）</li>
  <li><a href="/phpinfo.php">/phpinfo.php</a> —— 版本与配置泄露（版本矩阵入口）</li>
  <li><a href="/backup/www.zip">/backup/www.zip</a> —— 备份包泄露（R5）</li>
  <li><a href="/admin/">/admin/</a> —— 后台入口（R3）</li>
</ul>
</body>
</html>
