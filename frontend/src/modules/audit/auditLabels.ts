import type { BadgeTone } from '@/design-system';
import type { Locale } from '@/i18n';
import { isSensitiveFormField, maskSensitiveValue } from '@/modules/campaigns/sensitiveFields';

const RESOURCE_LABELS: Record<string, [string, string]> = {
  user: ['用户', 'User'], smtp_account: ['SMTP 账号', 'SMTP Account'], smtp_pool: ['SMTP 发送池', 'SMTP Pool'],
  email_template: ['邮件模板', 'Email Template'], campaign: ['演练活动', 'Campaign'], person: ['人员', 'Person'],
  people: ['人员', 'People'], org_unit: ['组织单元', 'Org Unit'], membership: ['组织归属', 'Membership'],
  roster: ['目标名单', 'Roster'], roster_version: ['名单版本', 'Roster Version'], company: ['公司', 'Company'],
  site_service: ['落地站点', 'Landing Site'], site: ['落地站点', 'Landing Site'], site_asset: ['站点资源', 'Site Asset'],
  site_callback: ['回调捕获', 'Site Callback'], campaign_bundle: ['演练素材包', 'Campaign Bundle'],
  llm_config: ['LLM 配置', 'LLM Config'], attachment: ['附件', 'Attachment'], system_setting: ['系统设置', 'System Setting'],
  scenario: ['场景流程', 'Scenario'], drill_kit: ['模板中心条目', 'Template Hub Item'], code_template: ['代码模板', 'Code Template'],
  post_process_profile: ['后处理方案', 'Post-process Profile'], exe_build: ['EXE 构建', 'EXE Build'], exetools: ['EXE 工具', 'EXE Tools'],
  beacon_listener: ['监听器', 'Beacon Listener'], beacon_victim: ['受控端', 'Victim'], beacon_screenshot: ['受控端截图', 'Victim Screenshot'],
  beacon_tag_group: ['载荷标签组', 'Beacon Tag Group'], beacon_payload: ['演练载荷', 'Beacon Payload'], email_bounce: ['退信抑制', 'Bounce Suppression'],
  blocked_emails: ['拦截名单', 'Blocked Emails'], database: ['数据库', 'Database'], mcp_token: ['MCP 令牌', 'MCP Token'],
  access_guard: ['访问防护', 'Access Guard'], system: ['系统运行', 'System'],
};

const ACTION_LABELS: Record<string, [string, string]> = {
  auth_login: ['登录', 'Login'], auth_login_failed: ['登录失败', 'Login Failed'], auth_logout: ['登出', 'Logout'],
  auth_login_verify_busy: ['登录校验繁忙', 'Login Verify Busy'], auth_login_verify_rate: ['登录校验限流', 'Login Rate Limited'],
  auth_password_changed_offline: ['离线重置密码', 'Password Reset (Offline)'], auth_password_changed_online: ['在线重置密码', 'Password Reset (Online)'],
  smtp_account_created: ['创建 SMTP', 'Create SMTP'], smtp_account_updated: ['更新 SMTP', 'Update SMTP'], smtp_account_deleted: ['删除 SMTP', 'Delete SMTP'],
  smtp_accounts_batch_deleted: ['批量删除 SMTP', 'Batch Delete SMTP'], smtp_test_send: ['SMTP 测试发信', 'SMTP Test Send'], smtp_test_validate: ['SMTP 连通校验', 'Validate SMTP'],
  smtp_default_set: ['设为默认 SMTP', 'Set Default SMTP'], smtp_default_cleared: ['清除默认 SMTP', 'Clear Default SMTP'],
  smtp_pool_created: ['创建发送池', 'Create SMTP Pool'], smtp_pool_updated: ['更新发送池', 'Update SMTP Pool'], smtp_pool_deleted: ['删除发送池', 'Delete SMTP Pool'], smtp_pool_tested: ['测试发送池', 'Test SMTP Pool'],
  email_template_created: ['创建邮件模板', 'Create Template'], email_template_updated: ['更新邮件模板', 'Update Template'], email_template_deleted: ['删除邮件模板', 'Delete Template'],
  email_templates_batch_deleted: ['批量删除邮件模板', 'Batch Delete Templates'], email_template_cloned: ['克隆邮件模板', 'Clone Template'], email_templates_imported: ['导入邮件模板', 'Import Templates'],
  campaign_created: ['创建演练', 'Create Campaign'], campaign_updated: ['更新演练', 'Update Campaign'], campaign_deleted: ['删除演练', 'Delete Campaign'],
  campaigns_batch_deleted: ['批量删除演练', 'Batch Delete Campaigns'], campaign_start: ['启动演练', 'Start Campaign'], campaign_pause: ['暂停演练', 'Pause Campaign'],
  campaign_complete: ['完成演练', 'Complete Campaign'], campaign_cancel: ['取消演练', 'Cancel Campaign'], campaign_send: ['发送邮件', 'Send Emails'],
  campaign_test_send: ['测试发信', 'Test Send'], campaign_resend: ['重发邮件', 'Resend Email'], campaign_retry_failed: ['重试失败邮件', 'Retry Failed'],
  campaign_cloned: ['克隆演练', 'Clone Campaign'], campaign_targets_added: ['添加目标', 'Add Targets'], campaign_target_removed: ['移除目标', 'Remove Target'],
  campaign_targets_removed: ['批量移除目标', 'Batch Remove Targets'], campaign_links_generated: ['生成分发链接', 'Generate Links'], campaign_links_revoked: ['撤销分发链接', 'Revoke Links'],
  campaign_attachment_downloaded: ['下载目标附件', 'Download Target Attachment'], campaign_attachments_exported: ['批量导出附件', 'Export Attachments'],
  campaign_archived: ['归档演练', 'Archive Campaign'], campaign_restored: ['恢复归档演练', 'Restore Campaign'], campaign_archive_downloaded: ['下载归档包', 'Download Archive'],
  campaign_bundle_exported: ['导出素材包', 'Export Bundle'], campaign_bundle_imported: ['导入素材包', 'Import Bundle'],
  campaign_canary_send: ['发起先导试跑', 'Run Canary Test'], campaign_canary_clear: ['清空试跑记录', 'Clear Canary Data'],
  org_unit_created: ['创建组织单元', 'Create Org Unit'], org_unit_updated: ['更新组织单元', 'Update Org Unit'], org_unit_moved: ['移动组织单元', 'Move Org Unit'], org_unit_deleted: ['删除组织单元', 'Delete Org Unit'],
  membership_assigned: ['添加任职', 'Assign Membership'], membership_ended: ['结束任职', 'End Membership'], memberships_batch_ended: ['批量移出部门', 'Batch End Memberships'], membership_promoted: ['设为主归属', 'Promote Membership'],
  roster_created: ['创建名单', 'Create Roster'], roster_updated: ['更新名单', 'Update Roster'], roster_deleted: ['删除名单', 'Delete Roster'], rosters_batch_deleted: ['批量删除名单', 'Batch Delete Rosters'],
  roster_member_added: ['添加名单成员', 'Add Roster Member'], roster_members_added: ['批量添加名单成员', 'Add Roster Members'], roster_member_removed: ['移除名单成员', 'Remove Roster Member'], roster_members_batch_removed: ['批量移除名单成员', 'Batch Remove Roster Members'],
  roster_version_created: ['创建名单版本', 'Create Roster Version'], roster_version_published: ['发布名单版本', 'Publish Roster Version'], roster_version_deleted: ['删除名单版本', 'Delete Roster Version'],
  person_created: ['添加人员', 'Create Person'], person_updated: ['更新人员', 'Update Person'], person_deleted: ['删除人员', 'Delete Person'], persons_batch_deleted: ['批量删除人员', 'Batch Delete People'],
  people_create: ['添加人员', 'Create Person'], people_update: ['更新人员', 'Update Person'], people_delete: ['删除人员', 'Delete Person'],
  people_import: ['批量导入人员', 'Import People'], people_import_csv: ['CSV 批量导入人员', 'Import People CSV'], person_risk_viewed: ['查看风险画像', 'View Risk Profile'], people_clear: ['清空成员', 'Clear People'],
  site_service_created: ['创建站点', 'Create Site'], site_service_updated: ['更新站点', 'Update Site'], site_service_deleted: ['删除站点', 'Delete Site'],
  site_service_started: ['启动站点', 'Start Site'], site_service_stopped: ['停止站点', 'Stop Site'], site_service_preview_link_created: ['生成预览链接', 'Create Preview Link'],
  site_tunnel_started: ['启动 Cloudflare 隧道', 'Start Cloudflare Tunnel'], site_tunnel_stopped: ['停止 Cloudflare 隧道', 'Stop Cloudflare Tunnel'],
  site_tunnel_preview_link_created: ['生成隧道预览链接', 'Create Tunnel Preview Link'], site_tunnel_binary_download: ['下载 cloudflared 组件', 'Download cloudflared'],
  site_cert_uploaded: ['上传站点证书', 'Upload Site Cert'], site_cert_removed: ['移除站点证书', 'Remove Site Cert'], site_cert_expiring_soon: ['证书即将到期', 'Cert Expiring Soon'],
  site_asset_upload: ['上传站点资源', 'Upload Site Asset'], site_asset_delete: ['删除站点资源', 'Delete Site Asset'],
  site_callback_deleted: ['删除回调记录', 'Delete Callback'], site_callbacks_cleared: ['清空回调记录', 'Clear Callbacks'],
  site_services_batch_start: ['批量启动站点', 'Batch Start Sites'], site_services_batch_stop: ['批量停止站点', 'Batch Stop Sites'], site_services_batch_delete: ['批量删除站点', 'Batch Delete Sites'],
  llm_config_created: ['创建 LLM', 'Create LLM'], llm_config_updated: ['更新 LLM', 'Update LLM'], llm_config_deleted: ['删除 LLM', 'Delete LLM'],
  llm_connection_test: ['LLM 连通测试', 'Test LLM'], llm_config_probed: ['探测 LLM 连通性', 'Probe LLM Config'], llm_models_probed: ['拉取 LLM 模型列表', 'Fetch LLM Models'],
  attachment_created: ['创建动态附件', 'Create Dynamic Attachment'], attachment_updated: ['更新附件', 'Update Attachment'],
  attachment_uploaded: ['上传附件', 'Upload Attachment'], attachment_deleted: ['删除附件', 'Delete Attachment'], attachments_batch_deleted: ['批量删除附件', 'Batch Delete Attachments'],
  settings_updated: ['更新设置', 'Update Settings'], settings_cleared: ['清除设置', 'Clear Settings'],
  system_update_config_updated: ['更新升级配置', 'Update Upgrade Config'], system_update_staged: ['上传校验更新包', 'Stage Update Package'],
  system_update_discarded: ['丢弃待安装更新', 'Discard Staged Update'], system_update_applied: ['执行系统升级', 'Apply System Update'],
  email_bounce_added: ['新增退信抑制', 'Add Bounce Suppression'], email_bounce_removed: ['移除退信抑制', 'Remove Bounce Suppression'],
  geoip_download_started: ['下载 GeoIP 离线库', 'Download GeoIP Database'], geoip_uploaded: ['上传 GeoIP 离线库', 'Upload GeoIP Database'], geoip_removed: ['移除 GeoIP 离线库', 'Remove GeoIP Database'],
  geoip_zones_updated: ['更新内网网段标注', 'Update Intranet Zones'],
  retention_executed: ['执行数据保留清理', 'Run Data Retention'], db_backup_downloaded: ['下载数据库备份', 'Download DB Backup'], db_vacuumed: ['执行数据库整理', 'Vacuum Database'],
  scenario_created: ['创建场景', 'Create Scenario'], scenario_updated: ['更新场景', 'Update Scenario'], scenario_deleted: ['删除场景', 'Delete Scenario'], scenarios_batch_deleted: ['批量删除场景', 'Batch Delete Scenarios'],
  scenario_published: ['发布场景快照', 'Publish Scenario Snapshot'], scenario_imported: ['导入场景', 'Import Scenario'], scenario_duplicated: ['复制场景', 'Duplicate Scenario'],
  scenario_ai_generated: ['AI 生成场景', 'AI Generate Scenario'],
  drill_kit_created: ['创建模板库条目', 'Create Template Hub Item'], drill_kit_updated: ['更新模板库条目', 'Update Template Hub Item'], drill_kit_deleted: ['删除模板库条目', 'Delete Template Hub Item'],
  drill_kit_cloned: ['克隆模板库条目', 'Clone Template Hub Item'], drill_kit_instantiated: ['实例化模板库条目', 'Instantiate Template Hub Item'], drill_kit_imported: ['导入模板库条目', 'Import Template Hub Item'],
  access_guard_ban: ['访问防护封禁', 'Access Guard Ban'], access_guard_unban: ['访问防护解封', 'Access Guard Unban'],
  mcp_token_created: ['创建 MCP 令牌', 'Create MCP Token'], mcp_token_revoked: ['撤销 MCP 令牌', 'Revoke MCP Token'], mcp_stats_reset: ['清空 MCP 调用统计', 'Reset MCP Call Stats'],
  beacon_payload_revoked: ['吊销载荷', 'Revoke Payload'], exe_generated: ['生成 EXE', 'Build EXE'], code_generated: ['AI 生成代码', 'AI Generate Code'], exe_connectivity_test: ['连通性检测', 'Connectivity Test'],
  pe_check_signature: ['检查签名', 'Check PE Signature'], pe_extract_signature: ['提取签名', 'Extract PE Signature'], pe_remove_signature: ['移除签名', 'Remove PE Signature'],
  pe_copy_signature: ['复制签名', 'Copy PE Signature'], pe_add_signature: ['附加签名', 'Add PE Signature'], pe_replace_icon: ['替换图标', 'Replace PE Icon'],
  pe_copy_resources: ['复制资源', 'Copy PE Resources'], pe_strip_manifest: ['剥离清单', 'Strip Manifest'], pe_full_process: ['完整后处理', 'Full PE Process'],
  'code_template:create': ['创建代码模板', 'Create Code Template'], 'code_template:update': ['更新代码模板', 'Update Code Template'], 'code_template:delete': ['删除代码模板', 'Delete Code Template'],
  'post_process_profile:create': ['创建后处理方案', 'Create Profile'], 'post_process_profile:update': ['更新后处理方案', 'Update Profile'], 'post_process_profile:delete': ['删除后处理方案', 'Delete Profile'],
  'beacon_listener:create': ['创建监听器', 'Create Listener'], 'beacon_listener:update': ['更新监听器', 'Update Listener'], 'beacon_listener:delete': ['删除监听器', 'Delete Listener'],
  'beacon_listener:start': ['启动监听器', 'Start Listener'], 'beacon_listener:stop': ['停止监听器', 'Stop Listener'],
  'beacon_victim:delete': ['删除受控端', 'Delete Victim'], 'beacon_victim:delete_all': ['清空受控端', 'Clear Victims'], 'beacon_victim:delete_batch': ['批量删除受控端', 'Batch Delete Victims'], 'beacon_victim:export': ['导出受控端', 'Export Victims'],
  'beacon_screenshot:view_screenshot': ['查看截图', 'View Screenshot'], view_screenshot: ['查看截图', 'View Screenshot'],
  create: ['创建', 'Create'], update: ['更新', 'Update'], delete: ['删除', 'Delete'], delete_all: ['全部删除', 'Delete All'], delete_batch: ['批量删除', 'Batch Delete'],
  start: ['启动', 'Start'], stop: ['停止', 'Stop'], export: ['导出', 'Export'],
};

const SUMMARY_KEY_LABELS: Record<string, [string, string]> = {
  created: ['新增', 'created'], updated: ['更新', 'updated'], batches: ['批次', 'batches'], count: ['数量', 'count'], patches: ['补丁', 'patches'],
  queued: ['入队', 'queued'], removed: ['移除', 'removed'], revoked: ['吊销', 'revoked'], added: ['添加', 'added'], skipped: ['跳过', 'skipped'],
  attempted: ['尝试', 'attempted'], sent: ['成功发送', 'sent'], failed: ['失败', 'failed'], cleared: ['清理', 'cleared'],
  total: ['总计', 'total'], succeeded: ['成功', 'succeeded'], version: ['版本', 'version'], target_version: ['目标版本', 'target'],
  from: ['原版本', 'from'], to: ['新版本', 'to'], relation: ['变更类型', 'relation'], filename: ['文件', 'file'],
  hostname: ['域名', 'host'], days_left: ['剩余天数', 'days left'], restarting: ['自动重启', 'restarting'],
};

export function getAuditActionLabel(action: string, resourceType: string | undefined, locale: Locale): string {
  if (!action) return '—';
  const idx = locale === 'en-US' ? 1 : 0;
  const hit = (resourceType && ACTION_LABELS[`${resourceType}:${action}`]) || ACTION_LABELS[action];
  return hit ? hit[idx] : action.split('_').map(p => (p ? p[0]!.toUpperCase() + p.slice(1) : '')).join(' ');
}

export function getAuditResourceLabel(resourceType: string | undefined, locale: Locale): string {
  if (!resourceType) return '—';
  return RESOURCE_LABELS[resourceType]?.[locale === 'en-US' ? 1 : 0] ?? resourceType;
}

export function getAuditActionTone(action: string): BadgeTone {
  const s = action.toLowerCase();
  if (/(delete|remove|cancel|fail|revoke)/.test(s) || (s.includes('ban') && !s.includes('unban'))) return 'danger';
  if (/(create|start|complete|publish|unban|restore)/.test(s)) return 'success';
  if (/(update|pause|stop|move)/.test(s)) return 'warning';
  if (/(login|send|test|export)/.test(s)) return 'brand';
  return 'neutral';
}

export function formatAuditMetadataSummary(metadataJson: string | undefined, locale: Locale, max = 100, maskSensitive = false): string {
  if (!metadataJson || metadataJson === '{}') return '';
  let parsed: Record<string, unknown>;
  try {
    const raw: unknown = JSON.parse(metadataJson);
    if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return maskSensitive ? '••••' : metadataJson.slice(0, max);
    parsed = (maskSensitive ? maskSensitiveValue(raw) : raw) as Record<string, unknown>;
  } catch {
    return maskSensitive ? '••••' : metadataJson.slice(0, max);
  }
  const idx = locale === 'en-US' ? 1 : 0;
  const parts: string[] = [];
  for (const [k, v] of Object.entries(parsed)) {
    if (typeof v !== 'string' && typeof v !== 'number' && typeof v !== 'boolean') continue;
    let text = String(v);
    if (maskSensitive) {
      if (isSensitiveFormField(k)) {
        text = '••••••••';
      } else if (k === 'email' || k === 'address' || k === 'target' || text.includes('@')) {
        const at = text.indexOf('@');
        text = at > 0 ? `${text[0]}***${text.slice(at)}` : text.length > 2 ? `${text.slice(0, 2)}***` : '***';
      }
    }
    const lbl = SUMMARY_KEY_LABELS[k];
    parts.push(k === 'name' || k === 'label' || k === 'email' ? text : lbl ? `${lbl[idx]} ${text}` : `${k}=${text}`);
  }
  const joined = parts.join(' · ');
  return joined.length > max ? `${joined.slice(0, max - 1)}…` : joined;
}

export function maskActorLabel(raw: string): string {
  if (!raw || raw === 'system') return raw || 'system';
  return raw.length <= 2 ? `${raw[0]}*` : `${raw.slice(0, 2)}***`;
}

export function maskIpLabel(raw: string): string {
  if (!raw) return '—';
  if (raw.includes('.')) {
    const parts = raw.split('.');
    return parts.length === 4 ? `${parts[0]}.${parts[1]}.*.*` : '***';
  }
  if (raw.includes(':')) {
    const parts = raw.split(':').filter(Boolean);
    return parts.length >= 2 ? `${parts[0]}:${parts[1]}::*` : '::*';
  }
  return '***';
}
