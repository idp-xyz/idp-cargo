import { describe, expect, it } from 'vitest';
import { foundation } from './core';
import { semanticByTheme } from './semantic';
import { lightTheme, darkTheme } from './themes/index';
import { density } from './density';
import { productAccent } from './product-accents';

describe('foundation tokens', () => {
  it('has space scale', () => {
    expect(foundation.space).toBeDefined();
    expect(typeof foundation.space).toBe('object');
  });

  it('space.4 is 16px', () => {
    expect(foundation.space[4]).toBe('16px');
  });
});

describe('semanticByTheme', () => {
  it('has light theme tokens', () => {
    expect(semanticByTheme.light).toBeDefined();
    expect(typeof semanticByTheme.light).toBe('object');
  });

  it('has dark theme tokens', () => {
    expect(semanticByTheme.dark).toBeDefined();
    expect(Object.keys(semanticByTheme.dark).length).toBeGreaterThan(0);
  });
});

describe('themes', () => {
  it('lightTheme is defined', () => expect(lightTheme).toBeDefined());
  it('darkTheme is defined', () => expect(darkTheme).toBeDefined());
});

describe('density', () => {
  it('has compact mode', () => {
    expect(density.compact).toBeDefined();
  });

  it('has comfortable mode', () => {
    expect(density.comfortable).toBeDefined();
    expect(density.comfortable.rowHeight).toBe('36px');
  });
});

// The relative luminance of a #rrggbb colour (WCAG 2.x).
function luminance(hex: string): number {
  const [r, g, b] = [1, 3, 5].map((i) => {
    const c = parseInt(hex.slice(i, i + 2), 16) / 255;
    return c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
  });
  return 0.2126 * r + 0.7152 * g + 0.0722 * b;
}

function contrast(a: string, b: string): number {
  const [hi, lo] = [luminance(a), luminance(b)].sort((x, y) => y - x);
  return (hi + 0.05) / (lo + 0.05);
}

describe('product accents', () => {
  it('cargopai uses the CargoPai brand violet', () => {
    expect(productAccent.cargopai.accent).toBe('#3701FC');
  });
  it('the foreground on the cargopai accent meets WCAG AA for text', () => {
    expect(contrast(productAccent.cargopai.accent, productAccent.cargopai.fg)).toBeGreaterThanOrEqual(4.5);
  });
});

describe('light tertiary text', () => {
  const lum = (hex: string) => {
    const [r, g, b] = [1, 3, 5].map((i) => parseInt(hex.slice(i, i + 2), 16) / 255).map((c) => (c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4));
    return 0.2126 * r! + 0.7152 * g! + 0.0722 * b!;
  };
  const contrast = (a: string, b: string) => {
    const [x, y] = [lum(a), lum(b)].sort((p, q) => q - p);
    return (x! + 0.05) / (y! + 0.05);
  };
  it('reads at WCAG AA (4.5:1) on every light surface', () => {
    const light = semanticByTheme.light as Record<string, string>;
    for (const bg of ['bg.canvas.default', 'bg.canvas.subtle', 'bg.surface.default', 'bg.surface.sunken', 'bg.surface.hover', 'bg.surface.active', 'bg.surface.selected']) {
      expect(contrast(light['text.tertiary']!, light[bg]!), bg).toBeGreaterThanOrEqual(4.5);
    }
  });
});
