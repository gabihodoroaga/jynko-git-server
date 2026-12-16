/** @type {import('tailwindcss').Config} */
module.exports = {
  content: ['./src/**/*.{html,ts}'],
  theme: {
    extend: {
      colors: {
        ink: {
          1: '#111827',
          2: '#4B5563',
          3: '#6B7280',
        },
        line: {
          DEFAULT: '#D1D5DB',
          soft: '#ECEEF2',
        },
        surface: {
          DEFAULT: '#FFFFFF',
          bar: '#FCFCFD',
          sub: '#F9FAFB',
          chip: '#F3F4F6',
        },
        accent: {
          DEFAULT: '#3B5BDB',
          hover: '#2B4EC7',
          wash: '#EDF2FF',
          line: '#D0DCFF',
        },
      },
      fontFamily: {
        sans: ['Inter', '-apple-system', 'BlinkMacSystemFont', '"Segoe UI"', 'Roboto', 'sans-serif'],
        mono: ['ui-monospace', 'SFMono-Regular', 'Menlo', 'Monaco', 'Consolas', 'monospace'],
      },
      borderRadius: {
        sm: '3px',
        md: '4px',
        lg: '6px',
      },
    },
  },
  plugins: [],
};
