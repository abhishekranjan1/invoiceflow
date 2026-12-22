import { describe, expect, it } from 'vitest';
import { formatMoney, minorDigits, parseMinor, sumByCurrency } from './money';
import { permissionsFor } from './roles';
import { ApiError, describeError } from './problem';
import { formatDate } from './dates';

describe('money', () => {
  it('formats minor units with the currency exponent', () => {
    expect(formatMoney({ amount: 123456, currency: 'USD' }, 'en-US')).toBe('$1,234.56');
    expect(formatMoney({ amount: 5, currency: 'USD' }, 'en-US')).toBe('$0.05');
    expect(formatMoney({ amount: 1500, currency: 'JPY' }, 'en-US')).toBe('¥1,500');
    expect(formatMoney({ amount: 12345, currency: 'KWD' }, 'en-US').replace(/\s/g, ' ')).toBe('KWD 12.345');
  });
  it('is exact for amounts beyond float precision', () => {
    expect(formatMoney({ amount: 900719925474099, currency: 'USD' }, 'en-US')).toBe('$9,007,199,254,740.99');
  });
  it('knows the minor digits', () => {
    expect(minorDigits('USD')).toBe(2);
    expect(minorDigits('JPY')).toBe(0);
  });
  it('parses typed amounts into minor units', () => {
    expect(parseMinor('1,250.50', 'USD')).toBe(125050);
    expect(parseMinor('12', 'USD')).toBe(1200);
    expect(parseMinor('12.5', 'USD')).toBe(1250);
    expect(parseMinor('0.07', 'USD')).toBe(7);
    expect(parseMinor('12.345', 'USD')).toBeNull();
    expect(parseMinor('abc', 'USD')).toBeNull();
    expect(parseMinor('', 'USD')).toBeNull();
    expect(parseMinor('1.5', 'JPY')).toBeNull();
  });
  it('sums per currency without mixing', () => {
    expect(sumByCurrency([{ amount: 100, currency: 'USD' }, { amount: 50, currency: 'EUR' }, { amount: 25, currency: 'USD' }]))
      .toEqual([{ currency: 'USD', amount: 125 }, { currency: 'EUR', amount: 50 }]);
  });
});

describe('role gating', () => {
  it('viewer and collections agent are read-only', () => {
    for (const r of ['viewer', 'collections_agent']) {
      expect(permissionsFor([r])).toEqual({ canManageDisputes: false, canRecordPayments: false, canRunReminders: false });
    }
  });
  it('finance resolves disputes and records payments but cannot run reminders', () => {
    expect(permissionsFor(['finance'])).toEqual({ canManageDisputes: true, canRecordPayments: true, canRunReminders: false });
  });
  it('admin can do everything', () => {
    expect(permissionsFor(['admin'])).toEqual({ canManageDisputes: true, canRecordPayments: true, canRunReminders: true });
  });
  it('no roles means no rights', () => {
    expect(permissionsFor(undefined).canRunReminders).toBe(false);
    expect(permissionsFor([]).canManageDisputes).toBe(false);
  });
});

describe('problems', () => {
  it('describes a problem document with detail and request id', () => {
    const e = new ApiError({ status: 409, title: 'Conflict', detail: 'Already open.', request_id: 'req_1' });
    expect(describeError(e)).toMatchObject({ detail: 'Already open.', requestId: 'req_1' });
  });
  it('falls back for plain errors', () => {
    expect(describeError(new Error('boom')).detail).toBe('boom');
  });
});

describe('dates', () => {
  it('shows a calendar date without a timezone shift', () => {
    expect(formatDate('2026-12-01')).toContain('1');
    expect(formatDate('2026-12-01')).toContain('2026');
  });
});
