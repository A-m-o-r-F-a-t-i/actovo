import { StrictMode, useEffect, useState } from 'react';
import { createRoot } from 'react-dom/client';
import App from './App';
import { desktopApi } from './api/client';
import './index.css';

function DesktopWindow() {
  const [statusWindow, setStatusWindow] = useState<boolean>();
  useEffect(() => {
    void desktopApi.isStatusWindow().then(setStatusWindow, () => setStatusWindow(false));
  }, []);
  if (statusWindow === undefined) return null;
  return <App statusWindow={statusWindow} />;
}

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <DesktopWindow />
  </StrictMode>,
);
