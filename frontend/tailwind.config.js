/** @type {import('tailwindcss').Config} */
export default {
  content: [
    "./index.html",
    "./src/**/*.{js,ts,jsx,tsx}",
  ],
  theme: {
    extend: {
      colors: {
        gray: {
          950: '#0b1322', 900: '#121e30', 800: '#263750', 700: '#415471',
          600: '#90a3be', 500: '#98abc5', 400: '#adbed6', 300: '#c9d6e9',
        },
        red: { 500: '#ff808b', 600: '#b82d42' },
        indigo: { 300: '#afc5ff', 400: '#93afff' },
      },
    },
  },
  plugins: [],
}
