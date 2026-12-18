import brandLogo from './assets/logo.png';
import brandIcon from './assets/logo-icon.png';

type FlowDevBrandProps = {
  variant?: 'wordmark' | 'icon';
  className?: string;
  alt?: string;
};

/** Supplied artwork, rendered at its original colors and proportions. */
export default function FlowDevBrand({ variant = 'wordmark', className = '', alt = '' }: FlowDevBrandProps) {
  const wordmark = variant === 'wordmark';
  return <span className={`flowdev-brand flowdev-brand--${variant}${className ? ` ${className}` : ''}`}>
    <img src={wordmark ? brandLogo : brandIcon} alt={alt} draggable={false} />
  </span>;
}
