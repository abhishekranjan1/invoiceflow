import type { Config } from 'tailwindcss';

export default {
  content: ['./index.html', './src/**/*.{ts,tsx}'],
  theme: {
    extend: {
      colors: {
        paper: '#faf6ee',
        card: '#fffdf8',
        line: '#e3dccb',
        ink: { DEFAULT: '#1f2a27', soft: '#4a5651' },
        teal: { DEFAULT: '#1b6b5a', dark: '#14503f', tint: '#e2f0ec' },
        amber: { tint: '#fbf0d6', ink: '#7a4b00' },
        rose: { tint: '#fbe4e1', ink: '#8f1d12' },
      },
      fontFamily: {
        heading: ['Fraunces', 'Iowan Old Style', 'Georgia', 'serif'],
        body: ['Outfit', 'system-ui', '-apple-system', 'Segoe UI', 'sans-serif'],
      },
    },
  },
} satisfies Config;
