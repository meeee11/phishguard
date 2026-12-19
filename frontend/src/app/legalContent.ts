import type { Locale } from '@/i18n';

export type LegalTab = 'terms' | 'privacy' | 'license';
interface LegalClause { heading: string; body: string }
interface LegalDocument { bannerTone: 'warning' | 'info'; bannerTitle: string; bannerBody: string; clauses: LegalClause[]; footnote: string }

const ZH_DOCS: Record<LegalTab, LegalDocument> = {
  terms: {
    bannerTone: 'warning',
    bannerTitle: '授权演练专用 · 严禁未授权使用',
    bannerBody: 'PHISHGUARD（fishtool）为自托管企业安全意识培训与授权钓鱼演练平台，仅限已获得目标组织明确书面授权的合法演练、培训及安全评估活动。',
    clauses: [
      { heading: '一、书面授权前提', body: '使用本系统发起任何钓鱼演练、落地站点托管、测试邮件投递或载荷验证前，操作者必须已取得目标组织及相关资产所有方的明确书面授权，并严格限定在授权的域名、邮箱、主机与时间窗口内执行。' },
      { heading: '二、法律法规与内部合规审批', body: '使用者须严格遵守所在国家与地区的网络安全、数据保护、个人信息保护及反电信网络诈骗等相关法律法规，并在演练启动前完成必要的企业内部审批（如信息安全、法务、人力资源或管理层备案）。' },
      { heading: '三、严禁滥用行为', body: '严禁将本软件及其任意组件（包括邮件模板、多页交互场景、落地站点、载荷构建与反连通道）用于未授权渗透、真实凭据窃取、勒索、恶意传播、社会工程诈骗或其他任何违法违规用途。' },
      { heading: '四、按“现状”提供与免责声明', body: '本软件按「现状（AS IS）」提供，不附带任何明示或暗示的适用性、可靠性、安全性或无侵权担保。因未授权使用、违规部署、配置不当或滥用本软件所引发的一切法律责任、监管处罚及直接或间接损失，均由部署方与实际使用者自行承担，项目作者及贡献者不承担任何责任。' },
      { heading: '五、操作留痕与合规复核', body: '系统默认记录关键管理行为、演练启停、载荷构建及策略变更的审计日志。部署方应妥善保护管理控制台访问路径、强口令与传输加密（HTTPS），并定期复核审计记录。' },
    ],
    footnote: '继续登录或使用本控制台，即表示你已完整阅读、理解并承诺遵守上述全部条款。',
  },
  privacy: {
    bannerTone: 'info',
    bannerTitle: '纯自托管架构 · 无开发者遥测上传',
    bannerBody: '本平台采用单文件本地部署模式，所有演练配置、受众名单、交互日志与截屏证据均保存在部署方本地数据目录，不会向项目作者或任何未配置的第三方发送遥测数据。',
    clauses: [
      { heading: '一、数据本地存储与控制权', body: '部署方完全掌控本实例产生和导入的全部数据（默认位于本地 data/ 目录下的 SQLite 数据库与证据目录）。项目方无法访问、查看或恢复部署方实例中的任何数据。' },
      { heading: '二、最小化采集与口令防护建议', body: '开展企业演练时应遵循数据最小化原则，仅收集评估安全意识所需的必要指标；建议在模拟表单中开启凭据脱敏/掩码策略，避免长期留存员工真实明文口令或无关个人敏感信息。' },
      { heading: '三、敏感配置加密与展示脱敏', body: '系统使用本地主密钥加密保存 SMTP 账号密码、大模型 API Key 与 Webhook 签名密钥等敏感凭据；态势大屏、演练报告与归档导出均提供一键隐私脱敏开关，降低内部展示泄密风险。' },
      { heading: '四、数据保留、归档与安全清理', body: '管理员可在「系统设置 → 运行概览」中配置数据保留周期、执行在线备份与冷存储归档。演练项目结束后，部署方应依据企业数据治理制度及时归档或安全删除演练明细数据。' },
      { heading: '五、主动配置的外部集成边界', body: '当管理员主动配置外部 SMTP 服务、第三方大模型 API、飞书/企业微信/钉钉/通用 Webhook、Cloudflare Tunnel 或离线 GeoIP 数据库下载时，相关出站请求将按配置发往对应外部目标，部署方应自行评估并承担外部服务的隐私与合规义务。' },
    ],
    footnote: '部署方作为本实例的数据控制者，负责落实组织内部的告知义务、数据权限分级与合规留存策略。',
  },
  license: {
    bannerTone: 'info',
    bannerTitle: 'GNU Affero General Public License v3.0 (AGPL-3.0)',
    bannerBody: 'Copyright © 2026 meeee11 · PHISHGUARD (fishtool). 本软件依据 GNU AGPL-3.0 开源许可证发布。',
    clauses: [
      { heading: '一、使用、修改与分发权限', body: '在遵守 AGPL-3.0 协议条款的前提下，你可以自由运行、学习、修改和再分发本软件的源代码或编译产物。' },
      { heading: '二、网络服务开源义务（Affero 条款）', body: '若你对外分发修改后的版本，或通过网络向他人提供修改后的版本作为在线服务（SaaS / 远程控制台访问），须依照 AGPL-3.0 第 13 条以相同许可证向用户提供对应完整源代码，并保留原有版权与许可声明。' },
      { heading: '三、无担保与责任限制（第 15 / 16 条）', body: '在适用法律允许的范围内，本程序不提供任何形式的明示或暗示担保（包括但不限于适销性及特定用途适用性担保）。除非适用法律强制要求或书面同意，版权持有人及贡献者不对使用或无法使用本程序所造成的任何损害承担责任。' },
      { heading: '四、完整许可正文获取', body: '完整英文许可证正文见源代码仓库根目录 LICENSE 文件，以及随发布压缩包附带的文档目录。' },
    ],
    footnote: '依据 AGPL-3.0 第 0 条「Appropriate Legal Notices」要求在交互式管理界面提供本版权、无担保及许可声明。',
  },
};

const EN_DOCS: Record<LegalTab, LegalDocument> = {
  terms: {
    bannerTone: 'warning',
    bannerTitle: 'Authorized Security Drills Only · Unauthorized Use Prohibited',
    bannerBody: 'PHISHGUARD (fishtool) is a self-hosted enterprise security-awareness training and phishing simulation platform intended solely for authorized internal drills, training, and penetration assessments with explicit prior written permission.',
    clauses: [
      { heading: '1. Prior Written Authorization Required', body: 'Before launching any phishing campaign, landing site, test email, or payload validation, operators must hold explicit written authorization from the target organization and asset owners, and stay strictly within the approved domains, recipients, hosts, and schedule.' },
      { heading: '2. Legal & Organizational Compliance', body: 'Operators are solely responsible for complying with all applicable cybersecurity, data-protection, privacy, and anti-fraud laws in their jurisdiction, as well as obtaining required internal sign-off (Security, Legal, HR, or executive leadership).' },
      { heading: '3. Strictly Prohibited Misuse', body: 'Using this software or any of its components (email templates, interactive scenarios, landing sites, payload builder, or callback listeners) for unauthorized access, real credential theft, extortion, malware distribution, or any unlawful activity is strictly prohibited.' },
      { heading: '4. "AS IS" Disclaimer & Assumption of Risk', body: 'This software is provided "AS IS" without warranty of any kind, express or implied. All legal liability, regulatory consequences, and direct or indirect damages arising from unauthorized use, misconfiguration, or misuse rest solely with the operator and deploying organization; the authors and contributors assume no liability.' },
      { heading: '5. Audit Trail & Operational Hygiene', body: 'Administrative actions, configuration changes, drill launches, payload builds, and connectivity probes are logged to the audit trail by default. Operators should protect the admin console path, enforce strong passwords and TLS, and review audit logs periodically.' },
    ],
    footnote: 'By signing in or continuing to use this console, you confirm that you have read, understood, and agreed to comply with all terms above.',
  },
  privacy: {
    bannerTone: 'info',
    bannerTitle: '100% Self-Hosted · Zero Developer Telemetry',
    bannerBody: 'PHISHGUARD runs locally on your own infrastructure. All campaign configurations, recipient lists, interaction logs, and screenshot evidence stay within your local data directory and are never sent to the developers.',
    clauses: [
      { heading: '1. Local Data Ownership', body: 'The deploying organization maintains sole custody of all imported and generated records stored in the local data/ directory (SQLite database and evidence storage). The project authors cannot access, inspect, or recover your instance data.' },
      { heading: '2. Data Minimization & Credential Safety', body: 'Collect only the minimum metrics required to measure security awareness. Enable masking/redaction policies on simulated forms and avoid retaining real employee plaintext passwords or unnecessary personal data.' },
      { heading: '3. Credential Encryption & Display Masking', body: 'Sensitive integration secrets (SMTP credentials, LLM API keys, webhook signing secrets) are encrypted at rest with the local master key. War Room dashboards, drill reports, and exports include one-click privacy masking to prevent shoulder-surfing or report leaks.' },
      { heading: '4. Retention, Archival & Secure Disposal', body: 'Administrators can configure retention policies, online backups, and cold-storage archives under System Settings → Operations. Once a drill concludes, archive or securely purge sensitive records in line with your corporate governance policy.' },
      { heading: '5. Operator-Configured External Integrations', body: 'When an administrator explicitly configures external relays or endpoints (SMTP providers, LLM APIs, Feishu/WeCom/DingTalk/generic webhooks, Cloudflare Tunnels, or offline GeoIP downloads), outbound data flows only to those configured services under the operator’s own compliance responsibility.' },
    ],
    footnote: 'As the data controller of this self-hosted instance, the deploying organization is responsible for internal notice, access control, and retention compliance.',
  },
  license: {
    bannerTone: 'info',
    bannerTitle: 'GNU Affero General Public License v3.0 (AGPL-3.0)',
    bannerBody: 'Copyright © 2026 meeee11 · PHISHGUARD (fishtool). Licensed under the GNU Affero General Public License v3.0.',
    clauses: [
      { heading: '1. Freedoms to Use, Modify & Distribute', body: 'Subject to the terms of AGPL-3.0, you may freely run, inspect, modify, and redistribute the source code or compiled binaries of this software.' },
      { heading: '2. Network Interaction Copyleft (Section 13)', body: 'If you distribute a modified version or allow users to interact with a modified version remotely over a computer network, you must make the Corresponding Source available under AGPL-3.0 and preserve copyright and license notices.' },
      { heading: '3. Disclaimer of Warranty & Limitation of Liability (Sections 15–16)', body: 'There is no warranty for the program, to the extent permitted by applicable law. Unless required by applicable law or agreed to in writing, copyright holders and contributors are not liable for any damages arising out of the use or inability to use the program.' },
      { heading: '4. Full License Text', body: 'The complete verbatim AGPL-3.0 text is distributed in the LICENSE file at the root of the repository and bundled inside release packages.' },
    ],
    footnote: 'Displayed as Appropriate Legal Notices for an interactive user interface under Section 0 of AGPL-3.0.',
  },
};

export const getLegalDocument = (locale: Locale, tab: LegalTab): LegalDocument =>
  (locale === 'en-US' ? EN_DOCS : ZH_DOCS)[tab];
