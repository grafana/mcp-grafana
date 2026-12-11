import { getErrorCardStyles } from './ErrorCard.styles';
import type { ErrorViewResult } from './types';

const formatTime = (value: string) => new Date(value).toLocaleString();

export function ErrorCard({ result }: { result: ErrorViewResult }) {
  const styles = getErrorCardStyles();
  const frames = result.latestEvent?.frames ?? [];
  return (
    <div className={styles.card}>
      <dl className={styles.facts}>
        <div className={styles.fact}>
          <dt className={styles.factLabel}>Events</dt>
          <dd className={styles.factValue}>{result.eventCount.toLocaleString()}</dd>
        </div>
        <div className={styles.fact}>
          <dt className={styles.factLabel}>First seen</dt>
          <dd className={styles.factValue}>{formatTime(result.firstSeen)}</dd>
        </div>
        <div className={styles.fact}>
          <dt className={styles.factLabel}>Last seen</dt>
          <dd className={styles.factValue}>{formatTime(result.lastSeen)}</dd>
        </div>
      </dl>
      <section aria-labelledby="error-card-stack">
        <h2 id="error-card-stack" className={styles.heading}>Stack trace</h2>
        {frames.length ? (
          <ol className={styles.frames} aria-label="Stack frames">
            {frames.map((frame, index) => (
              <li key={index} className={styles.frame} data-in-app={frame.inApp === true}>
                <span className={styles.location}>
                  {frame.filename ?? 'unknown file'}
                  {frame.lineno ? `:${frame.lineno}` : ''}
                </span>
                <span>{frame.function ?? ''}</span>
              </li>
            ))}
          </ol>
        ) : (
          <p className={styles.empty}>The latest event has no stack trace.</p>
        )}
      </section>
    </div>
  );
}
