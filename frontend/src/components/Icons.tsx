// Inline icons (stroke or fill), sized by the caller.
type P = { size?: number; className?: string };
const svg = (size = 24) => ({ width: size, height: size, viewBox: "0 0 24 24", "aria-hidden": true as const });

export const HomeIcon = ({ size, className }: P) => (
  <svg {...svg(size)} className={className} fill="currentColor"><path d="M3 10.2 12 3l9 7.2V20a1 1 0 0 1-1 1h-5.5v-6h-5v6H4a1 1 0 0 1-1-1z" /></svg>
);
export const SearchIcon = ({ size, className }: P) => (
  <svg {...svg(size)} className={className} fill="none" stroke="currentColor" strokeWidth={2}><circle cx="11" cy="11" r="7" /><path d="M20 20l-3.5-3.5" /></svg>
);
export const PlusSquareIcon = ({ size, className }: P) => (
  <svg {...svg(size)} className={className} fill="none" stroke="currentColor" strokeWidth={2}><rect x="3" y="3" width="18" height="18" rx="5" /><path d="M12 8v8M8 12h8" /></svg>
);
export const SendIcon = ({ size, className }: P) => (
  <svg {...svg(size)} className={className} fill="none" stroke="currentColor" strokeWidth={2}><path d="M21 4 3 11l7 3 3 7z" /><path d="m10 14 5-5" /></svg>
);
export const HeartIcon = ({ size, className }: P) => (
  <svg {...svg(size)} className={className} fill="currentColor"><path d="M12 21s-7.5-4.6-9.5-9.3C1 8 3.4 4.5 7 4.5c2 0 3.4 1 5 2.8 1.6-1.8 3-2.8 5-2.8 3.6 0 6 3.5 4.5 7.2C19.5 16.4 12 21 12 21z" /></svg>
);
export const CommentIcon = ({ size, className }: P) => (
  <svg {...svg(size)} className={className} fill="currentColor"><path d="M12 3C6.5 3 2 6.9 2 11.7c0 2.6 1.3 4.9 3.4 6.5L4.6 22l4.3-2.3c1 .3 2 .4 3.1.4 5.5 0 10-3.9 10-8.7S17.5 3 12 3z" /></svg>
);
export const BookmarkIcon = ({ size, className }: P) => (
  <svg {...svg(size)} className={className} fill="currentColor"><path d="M6 2h12a1 1 0 0 1 1 1v19l-7-4.5L5 22V3a1 1 0 0 1 1-1z" /></svg>
);
export const ShareIcon = ({ size, className }: P) => (
  <svg {...svg(size)} className={className} fill="currentColor"><path d="M13 4v4C6 9 3 14 2 20c2.5-3.5 6-5.1 11-5.1V19l9-7.5z" /></svg>
);
export const MusicIcon = ({ size, className }: P) => (
  <svg {...svg(size)} className={className} fill="currentColor"><path d="M9 18V5l12-2v13" /><circle cx="6" cy="18" r="3" /><circle cx="18" cy="16" r="3" /></svg>
);
export const CloseIcon = ({ size, className }: P) => (
  <svg {...svg(size)} className={className} fill="none" stroke="currentColor" strokeWidth={2.4}><path d="M6 6l12 12M18 6 6 18" /></svg>
);
export const VolumeIcon = ({ size, className, muted }: P & { muted?: boolean }) => (
  <svg {...svg(size)} className={className} fill="none" stroke="currentColor" strokeWidth={2}>
    <path d="M11 5 6 9H3v6h3l5 4z" fill="currentColor" />
    {muted ? <path d="m16 9 5 6m0-6-5 6" /> : <path d="M15.5 8.5a5 5 0 0 1 0 7M18.5 5.5a9 9 0 0 1 0 13" />}
  </svg>
);
export const XrayIcon = ({ size, className }: P) => (
  <svg {...svg(size)} className={className} fill="none" stroke="currentColor" strokeWidth={2}><circle cx="12" cy="12" r="3" /><path d="M2 12s3.5-7 10-7 10 7 10 7-3.5 7-10 7S2 12 2 12z" /></svg>
);
