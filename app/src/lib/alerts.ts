import type { AlertRule, AlertRuleInput } from '@/api/client';
import type { Palette } from '@/theme';

export type AlertState = AlertRule['state']['state'];
export type Comparator = AlertRule['comparator'];

export const COMPARATORS: { id: Comparator; symbol: string }[] = [
  { id: 'gt', symbol: '>' },
  { id: 'gte', symbol: '≥' },
  { id: 'lt', symbol: '<' },
  { id: 'lte', symbol: '≤' },
  { id: 'eq', symbol: '=' },
];

export const SEVERITIES = ['info', 'warning', 'critical'] as const;

/** Levels a simple rule can count, most severe first ("unknown" has no severity to alert on). */
export const RULE_LEVELS = ['fatal', 'error', 'warning', 'info'] as const;
export type RuleLevel = (typeof RULE_LEVELS)[number];

/** Quick picks for a simple rule's time window. */
export const WINDOW_CHOICES = ['1m', '5m', '15m', '1h'] as const;

export const DEFAULT_MAX_LOG_LINES = 50;
export const MAX_LOG_LINES = 200;

export function comparatorSymbol(c: Comparator): string {
  return COMPARATORS.find((x) => x.id === c)?.symbol ?? c;
}

/** "value > 10 for 2m", the condition in one line. */
export function describeCondition(r: Pick<AlertRule, 'comparator' | 'threshold' | 'for_duration'>): string {
  const base = `value ${comparatorSymbol(r.comparator)} ${r.threshold}`;
  const f = r.for_duration;
  return f && f !== '0s' ? `${base} for ${f}` : base;
}

export function stateColor(state: AlertState | 'resolved', t: Palette): string {
  switch (state) {
    case 'firing':
      return t.danger;
    case 'pending':
      return t.levels.warning;
    case 'resolved':
      return t.levels.info;
    default:
      return t.textDim;
  }
}

export function formatValue(v: number): string {
  return Number.isInteger(v) ? String(v) : v.toFixed(2);
}

/** Matches the server's duration syntax (15s, 5m, 1.5h, 2d); "0s" and empty mean none. */
export function validDuration(s: string, allowZero: boolean): boolean {
  const v = s.trim();
  if (v === '') return allowZero;
  if (/^0+(\.0+)?(ms|s|m|h|d|w)?$/.test(v)) return allowZero;
  return /^\d+(\.\d+)?(ms|s|m|h|d|w)$/.test(v);
}

/** A rule built from a service and level, rather than a hand-written query. */
export function isSimpleRule(r: Pick<AlertRule, 'service'>): boolean {
  return !!r.service;
}

/** "error and above", "error", or "any level". */
export function describeLevel(level: string, andAbove: boolean): string {
  if (!level) return 'any level';
  return andAbove && level !== 'fatal' && level !== 'unknown' ? `${level} and above` : level;
}

/** "api · ≥ 5 × error and above in 5m · emails the log lines", a simple rule in one line. */
export function describeSimple(
  r: Pick<AlertRule, 'service' | 'level' | 'level_and_above' | 'comparator' | 'threshold' | 'window' | 'send_logs' | 'match_text' | 'exclude_text'>,
): string {
  const parts = [
    r.service,
    `${comparatorSymbol(r.comparator)} ${r.threshold} × ${describeLevel(r.level, r.level_and_above)} in ${r.window}`,
  ];
  if (r.match_text) parts.push(`including "${r.match_text}"`);
  if (r.exclude_text) parts.push(`excluding "${r.exclude_text}"`);
  if (r.send_logs) parts.push('sends log lines');
  return parts.join(' · ');
}

/** The request body that recreates a rule unchanged, with optional overrides (e.g. enabled). */
export function ruleToInput(r: AlertRule, over: Partial<AlertRuleInput> = {}): AlertRuleInput {
  const base: AlertRuleInput = {
    name: r.name, comparator: r.comparator, threshold: r.threshold, window: r.window, for_duration: r.for_duration,
    cooldown: r.cooldown, severity: r.severity, enabled: r.enabled, notify_channel_ids: r.notify_channel_ids,
  };
  if (!isSimpleRule(r)) return { ...base, query: r.query, ...over };
  return {
    ...base, service: r.service, level: r.level as AlertRuleInput['level'], level_and_above: r.level_and_above,
    match_text: r.match_text, exclude_text: r.exclude_text, send_logs: r.send_logs, max_log_lines: r.max_log_lines, ...over,
  };
}
