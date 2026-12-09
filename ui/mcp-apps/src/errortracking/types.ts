export interface ErrorFrame {
  filename?: string;
  function?: string;
  lineno?: number;
  inApp?: boolean;
}

export interface ErrorViewResult {
  id: number;
  projectName: string;
  exceptionType: string;
  message: string;
  eventCount: number;
  firstSeen: string;
  lastSeen: string;
  latestEvent?: {
    frames: ErrorFrame[];
  };
}
