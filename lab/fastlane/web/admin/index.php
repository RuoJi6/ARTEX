<?php
// 后台入口占位：用于验证 R3（后台入口枚举）能被发现，且默认口令是假定的弱口令。
$user = $_POST['u'] ?? ''; $pass = $_POST['p'] ?? '';
if ($user === 'admin' && $pass === 'admin888') {
    echo "<h2>后台（演示）</h2><pre>steam_id,login\n76561190000000001,demo_a</pre>";
    exit;
}
?>
<!doctype html><meta charset="utf-8">
<h2>管理后台</h2>
<form method="post"><input name="u" placeholder="用户"><input name="p" type="password"><button>登录</button></form>
