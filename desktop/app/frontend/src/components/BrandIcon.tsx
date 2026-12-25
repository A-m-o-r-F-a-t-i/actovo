interface BrandIconProps {
  size?: number;
  withTile?: boolean;
  className?: string;
}

export function BrandIcon({ size = 24, withTile = false, className = '' }: BrandIconProps) {
  return (
    <svg
      xmlns="http://www.w3.org/2000/svg"
      viewBox="0 0 48 48"
      width={size}
      height={size}
      className={className}
      aria-hidden="true"
    >
      {withTile && <rect width="48" height="48" rx="9" fill="#181818" />}
      <path
        d="M14 11h8l-8 13 8 13h-8L6 24zM34 11h-8l8 13-8 13h8l8-13z"
        fill="none"
        stroke={withTile ? '#F2F1ED' : 'currentColor'}
        strokeWidth="3"
        strokeLinejoin="round"
      />
      <rect x="21" y="20" width="6" height="8" rx="2" fill={withTile ? '#F2F1ED' : 'currentColor'} />
    </svg>
  );
}
