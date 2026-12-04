export const errorMessages = {
  "error.intelligence_response_invalid": [
    "情报数据响应不完整，请刷新后重试",
    "The intelligence response is incomplete. Refresh to try again.",
  ],
  "error.backup_busy": ["已有备份或恢复正在进行", "A backup or restore is already in progress"],
  "error.backup_active_tasks": [
    "存在未暂停的运行中或排队中任务，请先暂停或等待任务完成后再下载备份",
    "Active or queued tasks are running. Pause them or wait for them to finish before downloading a backup.",
  ],
  "error.backup_update_running": [
    "更新正在进行中，无法恢复备份",
    "An update is in progress. The backup cannot be restored now.",
  ],
  "error.backup_invalid": ["备份包无效：{{message}}", "Invalid backup package: {{message}}"],
  "error.demo_backup_disabled": [
    "演示模式不支持备份与恢复，请在实际部署中使用",
    "Backup and restore are not available in the demo. Use them in a deployed instance.",
  ],
  "error.basic_auth_required": ["请先完成 HTTP Basic Auth 验证", "Complete HTTP Basic Auth verification first"],
  "error.auth_session_failed": ["认证会话生成失败", "Unable to create an authentication session"],
  "error.basic_auth_username_invalid": [
    "Basic Auth 用户名不能为空、超过 128 字节或包含冒号及控制字符",
    "The Basic Auth username is required, must not exceed 128 bytes, and cannot contain colons or control characters",
  ],
  "error.basic_auth_password_required": ["请先设置 Basic Auth 密码", "Set a Basic Auth password first"],
  "error.basic_auth_save_failed": ["Basic Auth 配置保存失败，请重试", "Could not save Basic Auth settings. Try again."],
  "error.unauthorized": ["未授权", "Unauthorized"],
  "error.token_expired": ["token 无效或已过期", "Your sign-in token is invalid or expired"],
  "error.data_unavailable": [
    "数据源暂时不可用，请稍后重试",
    "The data source is temporarily unavailable. Try again later.",
  ],
  "error.password_already_set": ["密码已设置", "A password has already been set"],
  "error.password_required": ["密码不能为空", "Password is required"],
  "error.password_too_short": ["密码长度至少 {{min}} 位", "Password must contain at least {{min}} characters"],
  "error.password_too_long": ["密码长度不能超过 {{max}} 字节", "Password must not exceed {{max}} bytes"],
  "error.password_hash_failed": ["密码加密失败", "Unable to secure the password"],
  "error.save_failed": ["保存失败", "Unable to save changes"],
  "error.token_failed": ["token 生成失败", "Unable to create a sign-in token"],
  "error.invalid_request": ["请求格式错误", "Invalid request format"],
  "error.new_password_required": ["新密码不能为空", "New password is required"],
  "error.password_not_initialized": ["密码未初始化，请先设置密码", "Set up a password first"],
  "error.current_password_incorrect": ["当前密码错误", "The current password is incorrect"],
  "error.invalid_credentials": ["用户名或密码错误", "Incorrect username or password"],
  "error.proxy_pool_no_available_nodes": [
    "代理池暂无可用节点，请先在代理设置中添加并启用节点",
    "No available nodes in the proxy pool. Add and enable a node in Proxy Settings first.",
  ],
  "error.proxy_route_invalid_mode": [
    "代理模式无效，必须是 inherit、direct、pool 或 proxy",
    "Invalid proxy mode. Must be inherit, direct, pool, or proxy.",
  ],
  "error.proxy_pool_node_not_found": [
    "未找到代理池节点：{{id}}",
    "Proxy pool node not found: {{id}}",
  ],
  "error.proxy_route_invalid_target": [
    "无效的容器路由目标（scope 必须为 task 或 session）",
    "Invalid container route target (scope must be task or session).",
  ],
  "error.proxy_route_invalid_url": [
    "代理地址无效：{{detail}}",
    "Invalid proxy URL: {{detail}}",
  ],
  "update.available": ["新版本", "Update available"],
  "update.hint": ["发现新版本 {{version}}，点击前往更新", "Version {{version}} is available. Click to update."],
} satisfies Record<string, readonly [string, string]>;
