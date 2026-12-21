import type { ICSInviteSpec, PDFDocSpec } from '@/api/content';
import type { Attachment } from '@/api/generated';
import type { Locale, TranslationKey } from '@/i18n';

export const isDynamicAttachmentKind = (kind?: string) =>
  kind === 'pdf_doc' || kind === 'ics_invite' || kind === 'docx_template';
export const isVirtualAttachmentKind = (kind?: string) =>
  kind === 'pdf_doc' || kind === 'ics_invite';
export const isPdfAttachment = (a: Attachment) =>
  a.kind === 'pdf_doc' ||
  a.content_type?.toLowerCase().split(';')[0]?.trim() === 'application/pdf' ||
  a.name.toLowerCase().endsWith('.pdf');

export type DynamicMode = 'pdf_doc' | 'ics_invite' | 'docx_template';
export type PdfThemeId = 'official_notice' | 'it_guide' | 'finance_check' | 'security_alert';

export const PDF_THEMES: ReadonlyArray<{ id: PdfThemeId; labelKey: TranslationKey; swatch: string; ring: string }> = [
  { id: 'official_notice', labelKey: 'attachments.pdf.theme.official_notice', swatch: 'bg-danger', ring: 'border-danger-border bg-danger-soft/70' },
  { id: 'it_guide', labelKey: 'attachments.pdf.theme.it_guide', swatch: 'bg-brand', ring: 'border-brand-border bg-brand-soft/70' },
  { id: 'finance_check', labelKey: 'attachments.pdf.theme.finance_check', swatch: 'bg-success', ring: 'border-success-border bg-success-soft/70' },
  { id: 'security_alert', labelKey: 'attachments.pdf.theme.security_alert', swatch: 'bg-warning', ring: 'border-warning-border bg-warning-soft/70' },
];

const DEFAULT_PDF: PDFDocSpec = {
  theme: 'finance_check',
  header_org: '{{.OrgName}} 人力与薪酬中心',
  doc_no: 'HR-2026-042',
  title: '2026 年度薪酬与专项补贴核对确认单',
  subtitle: '请于 3 个工作日内完成在线核验签收',
  greeting: '{{.DisplayName}} 您好：',
  body: '为确保本季度绩效奖金及专项津贴准确发放，系统已为您生成个人核对明细。\n\n请点击下方按钮或使用手机扫描二维码登录统一认证门户完成信息确认。如有疑问请联系综合薪酬组。',
  button_label: '前往门户核对并确认',
  show_url_text: true,
  include_qr: true,
  qr_caption: '移动端扫码快速核验（专属一次性令牌）',
  footer_note: '本文件仅限 {{.Email}} 本人查阅，请勿转发至外部渠道。',
  date_text: '',
};

const PDF_PRESETS: ReadonlyArray<{ key: TranslationKey; filename: string; spec: PDFDocSpec }> = [
  {
    key: 'attachments.pdf.preset.salary',
    filename: '2026年度薪酬与补贴核对确认单.pdf',
    spec: DEFAULT_PDF,
  },
  {
    key: 'attachments.pdf.preset.notice',
    filename: '关于开展全员账号安全合规复核的通知.pdf',
    spec: {
      theme: 'official_notice',
      header_org: '{{.OrgName}} 信息安全委员会',
      doc_no: '信安发〔2026〕18号',
      title: '关于开展全员办公账号与多因素认证复核的通知',
      subtitle: '各部门、各分支机构',
      greeting: '{{.DisplayName}} 同事：',
      body: '根据年度等保与内部审计要求，公司将于本周完成全体员工统一身份认证（SSO）与邮箱安全策略复核。\n\n请您务必在今日下班前点击下方链接或扫码登录安全核验通道，确认当前绑定设备与密保状态，逾期未确认将触发临时锁定。',
      button_label: '立即完成身份安全复核',
      show_url_text: true,
      include_qr: true,
      qr_caption: '微信 / 企业微信扫码进入复核页',
      footer_note: '发文单位：{{.OrgName}} 信息安全委员会',
      date_text: '',
    },
  },
  {
    key: 'attachments.pdf.preset.it',
    filename: '企业VPN与SSO证书升级操作指引.pdf',
    spec: {
      theme: 'it_guide',
      header_org: '{{.OrgName}} IT 运维支持中心',
      doc_no: 'IT-SOP-2026-09',
      title: '新版企业 VPN 与单点登录证书迁移指引',
      subtitle: '技术支持与终端合规组',
      greeting: '{{.DisplayName}}（{{.Email}}）您好：',
      body: '旧版远程接入网关证书即将到期，所有研发与办公终端需在切换窗口前完成个人凭证同步。\n\n操作步骤：\n1. 点击下方「开始在线迁移」按钮进入自助认证页；\n2. 核对您的域账号信息并下载更新配置；\n3. 完成后重启客户端即可生效。',
      button_label: '开始在线证书迁移',
      show_url_text: true,
      include_qr: true,
      qr_caption: '手机端扫码同步移动办公证书',
      footer_note: 'IT 服务台工单支持 · {{.OrgName}}',
      date_text: '',
    },
  },
  {
    key: 'attachments.pdf.preset.alert',
    filename: '账户异地登录风险核查单.pdf',
    spec: {
      theme: 'security_alert',
      header_org: '{{.OrgName}} 安全运营中心 (SOC)',
      doc_no: 'SOC-ALERT-8841',
      title: '检测到您的企业邮箱存在异常设备登录请求',
      subtitle: '请及时确认是否为本人操作',
      greeting: '{{.DisplayName}} 您好：',
      body: '安全监测系统于近期捕获到针对 {{.Email}} 的非常用地域登录尝试。为防止账号凭据泄露，请尽快核实近期登录会话记录。\n\n若非本人操作，请立即通过下方安全通道校验身份并重置会话令牌。',
      button_label: '查看登录详情并核验身份',
      show_url_text: true,
      include_qr: false,
      qr_caption: '',
      footer_note: '自动安全告警单据 · 请勿直接回复',
      date_text: '',
    },
  },
];

const DEFAULT_ICS: ICSInviteSpec = {
  summary: '{{.OrgName}} 全员信息安全与权限核查会',
  description: '您好 {{.DisplayName}}：\n\n请准时参加本次安全与账号权限核查说明会。会前请先通过您的专属会议签到与入会链接完成身份登记：\n{{.ClickURL}}\n\n会议资料将在签到后自动同步。',
  location: '{{.ClickURL}}',
  organizer_name: '',
  organizer_email: '',
  start_time: '',
  duration_min: 45,
  reminder_min: 15,
};

const ICS_PRESETS: ReadonlyArray<{ key: TranslationKey; filename: string; spec: ICSInviteSpec }> = [
  {
    key: 'attachments.ics.preset.security',
    filename: '全员信息安全与权限核查会.ics',
    spec: DEFAULT_ICS,
  },
  {
    key: 'attachments.ics.preset.salary',
    filename: '年度薪酬与绩效政策说明会.ics',
    spec: {
      summary: '{{.OrgName}} 年度薪酬与绩效政策说明会',
      description: '{{.DisplayName}} 您好：\n\n人力与财务中心将召开本年度薪酬调整与绩效核算沟通会。请提前点击专属入会与议程确认链接查看个人参考文档：\n{{.ClickURL}}',
      location: '{{.ClickURL}}',
      organizer_name: '人力与薪酬中心',
      organizer_email: '',
      start_time: '',
      duration_min: 60,
      reminder_min: 15,
    },
  },
];

const PDF_PRESETS_EN: ReadonlyArray<{ key: TranslationKey; filename: string; spec: PDFDocSpec }> = [
  {
    key: 'attachments.pdf.preset.salary',
    filename: '2026-Compensation-Subsidy-Confirmation.pdf',
    spec: {
      theme: 'finance_check',
      header_org: '{{.OrgName}} HR & Compensation Center',
      doc_no: 'HR-2026-042',
      title: '2026 Annual Compensation & Allowance Verification',
      subtitle: 'Please complete online confirmation within 3 business days',
      greeting: 'Dear {{.DisplayName}},',
      body: 'To ensure accurate disbursement of this quarter’s performance bonus and special allowances, your personal verification statement has been generated.\n\nPlease click the button below or scan the QR code to sign in to the unified portal and confirm your details. Contact Payroll Operations if you have any questions.',
      button_label: 'Review & Confirm in Portal',
      show_url_text: true,
      include_qr: true,
      qr_caption: 'Scan on mobile for one-time verification',
      footer_note: 'Confidential for {{.Email}} only. Do not forward externally.',
      date_text: '',
    },
  },
  {
    key: 'attachments.pdf.preset.notice',
    filename: 'Mandatory-Account-MFA-Compliance-Review.pdf',
    spec: {
      theme: 'official_notice',
      header_org: '{{.OrgName}} Information Security Committee',
      doc_no: 'SEC-2026-18',
      title: 'Notice of Mandatory Corporate Account & MFA Compliance Review',
      subtitle: 'All Departments and Regional Offices',
      greeting: 'Dear {{.DisplayName}},',
      body: 'In accordance with our annual security audit and compliance standards, all employees must complete a Unified SSO and corporate mailbox MFA review this week.\n\nPlease click the link below or scan the QR code before end of day to verify your bound devices and recovery settings. Unverified accounts may be temporarily locked.',
      button_label: 'Complete Security Review Now',
      show_url_text: true,
      include_qr: true,
      qr_caption: 'Scan to open the mobile verification portal',
      footer_note: 'Issued by {{.OrgName}} Information Security Committee',
      date_text: '',
    },
  },
  {
    key: 'attachments.pdf.preset.it',
    filename: 'Enterprise-VPN-SSO-Certificate-Upgrade-Guide.pdf',
    spec: {
      theme: 'it_guide',
      header_org: '{{.OrgName}} IT Operations Support',
      doc_no: 'IT-SOP-2026-09',
      title: 'Enterprise VPN & SSO Client Certificate Migration Guide',
      subtitle: 'Endpoint Compliance & Infrastructure Team',
      greeting: 'Hi {{.DisplayName}} ({{.Email}}),',
      body: 'The legacy remote access gateway certificate is expiring soon. All engineering and corporate workstations must synchronize personal credentials before the cutover window.\n\nSteps:\n1. Click "Start Online Migration" below to open the self-service portal;\n2. Verify your domain account details and download the updated profile;\n3. Restart the client to apply the new certificate.',
      button_label: 'Start Online Migration',
      show_url_text: true,
      include_qr: true,
      qr_caption: 'Scan on mobile to sync work profile',
      footer_note: 'IT Service Desk · {{.OrgName}}',
      date_text: '',
    },
  },
  {
    key: 'attachments.pdf.preset.alert',
    filename: 'Unusual-Sign-In-Security-Check.pdf',
    spec: {
      theme: 'security_alert',
      header_org: '{{.OrgName}} Security Operations Center (SOC)',
      doc_no: 'SOC-ALERT-8841',
      title: 'Unusual Device Sign-In Detected on Your Corporate Account',
      subtitle: 'Please confirm whether you recognize this activity',
      greeting: 'Hello {{.DisplayName}},',
      body: 'Our monitoring system detected a sign-in attempt to {{.Email}} from an unrecognized location. To protect your account credentials, please review recent session activity immediately.\n\nIf you do not recognize this sign-in, verify your identity through the secure channel below to revoke active session tokens.',
      button_label: 'Review Activity & Verify Identity',
      show_url_text: true,
      include_qr: false,
      qr_caption: '',
      footer_note: 'Automated Security Alert · Do not reply directly',
      date_text: '',
    },
  },
];

const ICS_PRESETS_EN: ReadonlyArray<{ key: TranslationKey; filename: string; spec: ICSInviteSpec }> = [
  {
    key: 'attachments.ics.preset.security',
    filename: 'All-Hands-Security-Access-Review.ics',
    spec: {
      summary: '{{.OrgName}} All-Hands Security & Access Review Briefing',
      description: 'Hello {{.DisplayName}},\n\nPlease attend this mandatory security and account access review session. Before joining, complete attendee check-in using your personal meeting link:\n{{.ClickURL}}\n\nBriefing materials will sync automatically after check-in.',
      location: '{{.ClickURL}}',
      organizer_name: '',
      organizer_email: '',
      start_time: '',
      duration_min: 45,
      reminder_min: 15,
    },
  },
  {
    key: 'attachments.ics.preset.salary',
    filename: 'Annual-Compensation-Policy-Briefing.ics',
    spec: {
      summary: '{{.OrgName}} Annual Compensation & Performance Policy Briefing',
      description: 'Dear {{.DisplayName}},\n\nHR and Finance will host the annual compensation adjustment and performance calibration briefing. Please open your personal agenda and reference link in advance:\n{{.ClickURL}}',
      location: '{{.ClickURL}}',
      organizer_name: 'HR & Compensation Center',
      organizer_email: '',
      start_time: '',
      duration_min: 60,
      reminder_min: 15,
    },
  },
];

export const getPdfPresets = (locale: Locale) => (locale === 'en-US' ? PDF_PRESETS_EN : PDF_PRESETS);
export const getIcsPresets = (locale: Locale) => (locale === 'en-US' ? ICS_PRESETS_EN : ICS_PRESETS);
export const getDefaultPdf = (locale: Locale): PDFDocSpec => getPdfPresets(locale)[0]!.spec;
export const getDefaultIcs = (locale: Locale): ICSInviteSpec => getIcsPresets(locale)[0]!.spec;

export const TEXT_VARS = ['{{.DisplayName}}', '{{.OrgName}}', '{{.Email}}', '{{.CampaignName}}'] as const;
export const ICS_VARS = ['{{.DisplayName}}', '{{.OrgName}}', '{{.Email}}', '{{.ClickURL}}'] as const;

export function rfc3339ToLocalInput(rfc: string): string {
  if (!rfc) return '';
  const d = new Date(rfc);
  if (Number.isNaN(d.getTime())) return '';
  const pad = (n: number) => String(n).padStart(2, '0');
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

export function localInputToRFC3339(localVal: string): string {
  if (!localVal.trim()) return '';
  const d = new Date(localVal);
  if (Number.isNaN(d.getTime())) return '';
  const pad = (n: number) => String(n).padStart(2, '0');
  const tzMin = -d.getTimezoneOffset();
  const sign = tzMin >= 0 ? '+' : '-';
  const abs = Math.abs(tzMin);
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}:00${sign}${pad(Math.floor(abs / 60))}:${pad(abs % 60)}`;
}
