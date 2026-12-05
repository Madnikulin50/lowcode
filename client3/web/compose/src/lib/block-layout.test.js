import { describe, it, expect } from 'vitest'
import {
  MIN_ROWS_BY_KIND,
  GLOBAL_MIN_ROWS,
  DEFAULT_BLOCK_ROWS,
  minRowsForKind,
  minRowsForBlock,
  defaultRowsForBlock,
} from './block-layout'

describe('block min-height resolution', () => {
  describe('minRowsForKind', () => {
    it('returns kind minimum from the table', () => {
      expect(minRowsForKind('Metric')).toBe(8)
      expect(minRowsForKind('RecordList')).toBe(20)
      expect(minRowsForKind('Geometry')).toBe(30)
    })

    it('falls back to global minimum for unknown kind', () => {
      expect(minRowsForKind('SomeNewKind')).toBe(GLOBAL_MIN_ROWS)
    })

    it('falls back to global minimum for missing kind', () => {
      expect(minRowsForKind(undefined)).toBe(GLOBAL_MIN_ROWS)
    })
  })

  describe('minRowsForBlock', () => {
    it('uses kind default when no override is set', () => {
      expect(minRowsForBlock({ kind: 'Chart' })).toBe(20)
      expect(minRowsForBlock({ kind: 'Chart', style: {} })).toBe(20)
      expect(minRowsForBlock({ kind: 'Chart', style: { minHeight: '' } })).toBe(20)
    })

    it('prefers a valid override over the kind default', () => {
      expect(minRowsForBlock({ kind: 'Metric', style: { minHeight: '300' } })).toBe(30)
      expect(minRowsForBlock({ kind: 'RecordList', style: { minHeight: '250' } })).toBe(25)
    })

    it('converts px to rows rounding up', () => {
      expect(minRowsForBlock({ kind: 'Metric', style: { minHeight: '51' } })).toBe(6)
      expect(minRowsForBlock({ kind: 'Metric', style: { minHeight: '301' } })).toBe(31)
    })

    it('clamps override below 50 px to the global minimum', () => {
      expect(minRowsForBlock({ kind: 'Metric', style: { minHeight: '0' } })).toBe(5)
      expect(minRowsForBlock({ kind: 'Metric', style: { minHeight: '10' } })).toBe(5)
      expect(minRowsForBlock({ kind: 'Metric', style: { minHeight: '49' } })).toBe(5)
      expect(minRowsForBlock({ kind: 'Metric', style: { minHeight: '50' } })).toBe(5)
    })

    it('ignores non-numeric overrides (kind default applies)', () => {
      expect(minRowsForBlock({ kind: 'Metric', style: { minHeight: 'abc' } })).toBe(8)
      expect(minRowsForBlock({ kind: 'Metric', style: { minHeight: '300px' } })).toBe(8)
    })

    it('ignores negative overrides (kind default applies)', () => {
      expect(minRowsForBlock({ kind: 'Metric', style: { minHeight: '-10' } })).toBe(8)
    })

    it('falls back to global minimum for unknown kinds', () => {
      expect(minRowsForBlock({ kind: 'SomeNewKind' })).toBe(5)
      expect(minRowsForBlock({})).toBe(5)
      expect(minRowsForBlock(undefined)).toBe(5)
    })

    it('override also applies to unknown kinds', () => {
      expect(minRowsForBlock({ kind: 'SomeNewKind', style: { minHeight: '200' } })).toBe(20)
    })
  })

  describe('defaultRowsForBlock', () => {
    it('returns previous default 15 for compact kinds', () => {
      expect(defaultRowsForBlock({ kind: 'Metric' })).toBe(15)
      expect(defaultRowsForBlock({ kind: 'Automation' })).toBe(15)
    })

    it('returns kind minimum when it is above the default', () => {
      expect(defaultRowsForBlock({ kind: 'RecordList' })).toBe(20)
      expect(defaultRowsForBlock({ kind: 'Calendar' })).toBe(25)
      expect(defaultRowsForBlock({ kind: 'AiChat' })).toBe(30)
    })

    it('respects override above the default', () => {
      expect(defaultRowsForBlock({ kind: 'Content', style: { minHeight: '400' } })).toBe(40)
    })

    it('returns the default for unknown kinds', () => {
      expect(defaultRowsForBlock({ kind: 'SomeNewKind' })).toBe(DEFAULT_BLOCK_ROWS)
    })
  })

  describe('MIN_ROWS_BY_KIND table', () => {
    it('keeps all minimums at or above the global minimum', () => {
      for (const rows of Object.values(MIN_ROWS_BY_KIND)) {
        expect(rows).toBeGreaterThanOrEqual(GLOBAL_MIN_ROWS)
      }
    })
  })
})
