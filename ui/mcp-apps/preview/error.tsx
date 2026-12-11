import { Button } from '../src/design';
import { useState } from 'react';
import { createRoot } from 'react-dom/client';
import { RenderErrorApp } from '../src/errortracking/RenderErrorApp';
import { trackedError } from './errorFixture';
import { getStyles } from './Preview.styles';
import '../styles.css';

function Preview() {
  const [dark, setDark] = useState(false);
  const [noStack, setNoStack] = useState(false);
  const styles = getStyles();
  return (
    <main className={styles.page} data-color-mode={dark ? 'dark' : 'light'}>
      <div className={styles.toolbar}>
        <Button onClick={() => setDark(!dark)}>{dark ? 'Light mode' : 'Dark mode'}</Button>
        <Button onClick={() => setNoStack(!noStack)}>{noStack ? 'Show stack trace' : 'Show no stack trace'}</Button>
        <span>Synthetic preview · shop-api KeyError</span>
      </div>
      <RenderErrorApp
        result={noStack ? { ...trackedError, latestEvent: undefined } : trackedError}
        colorMode={dark ? 'dark' : 'light'}
      />
    </main>
  );
}
createRoot(document.getElementById('root')!).render(<Preview />);
