const PATHS = {
  menu: "M4 7h16M4 12h16M4 17h16",
  plus: "M12 5v14M5 12h14",
  folder: "M3.5 7a1.5 1.5 0 0 1 1.5-1.5h4l2 2.5h8A1.5 1.5 0 0 1 20.5 9.5V17a1.5 1.5 0 0 1-1.5 1.5H5A1.5 1.5 0 0 1 3.5 17z",
  computer: "M4 5.5h16v10H4zM9 19.5h6M12 15.5v4",
  settings: "M4 7h9M17 7h3M4 17h3M11 17h9M15 5v4M9 15v4",
  more: "M5 12h.01M12 12h.01M19 12h.01",
  send: "M12 19V5M6 11l6-6 6 6",
  stop: "M7 7h10v10H7z",
  close: "M6 6l12 12M18 6L6 18",
  trash: "M4.5 7h15M9.5 7V4.5h5V7M6.5 7l1 13h9l1-13M10 11v5.5M14 11v5.5",
  shield: "M12 3.5l7 3v5c0 4.5-3 7.5-7 9-4-1.5-7-4.5-7-9v-5z",
  shieldAlert: "M12 3.5l7 3v5c0 4.5-3 7.5-7 9-4-1.5-7-4.5-7-9v-5zM12 8v4.5M12 16h.01",
  chevronDown: "M6 9l6 6 6-6",
  chevronRight: "M9 6l6 6-6 6",
  back: "M15 6l-6 6 6 6",
  approval: "M12 3.5l7 3v5c0 4.5-3 7.5-7 9-4-1.5-7-4.5-7-9v-5zM9 12l2 2 4-4",
  upload: "M12 16V5M7 10l5-5 5 5M5 19.5h14",
  download: "M12 5v11M7 11l5 5 5-5M5 19.5h14",
  camera: "M4 8h3.5L9 5.5h6L16.5 8H20v10.5H4zM12 16a3 3 0 1 0 0-6 3 3 0 0 0 0 6z",
  file: "M6 3.5h8l4 4v13H6zM14 3.5v4h4",
  clipboard: "M8 5H6v15.5h12V5h-2M9 3.5h6V7H9z",
  power: "M12 4v8M7.5 6.5a7 7 0 1 0 9 0",
  check: "M5 12.5l4.5 4.5L19 7.5",
  image: "M4 5.5h16v13H4zM4 15l4.5-4 3.5 3 3-2.5 5 4M9 9.5h.01",
  text: "M6 6.5h12M12 6.5v11M9.5 17.5h5",
  minus: "M5 12h14",
  fit: "M4 9V4h5M15 4h5v5M20 15v5h-5M9 20H4v-5",
  grip: "M9 6h.01M15 6h.01M9 12h.01M15 12h.01M9 18h.01M15 18h.01",
} as const;

export type IconName = keyof typeof PATHS;

export function Icon({ name, size = 20 }: { name: IconName; size?: number }) {
  return (
    <svg
      viewBox="0 0 24 24"
      width={size}
      height={size}
      fill="none"
      stroke="currentColor"
      strokeWidth="1.5"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden="true"
    >
      <path d={PATHS[name]} />
    </svg>
  );
}
