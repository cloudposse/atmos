/**
 * Exam countdown. The visible time updates every second; screen readers hear it only at 10, 5 and 1 minutes.
 */
import React, { useEffect, useRef, useState } from 'react';
import { formatDuration, remainingSeconds } from './scoring.mjs';
import styles from './styles.module.css';

const ANNOUNCE_AT = [600, 300, 60];

export default function Timer({ deadline, onExpire }: { deadline: number; onExpire: () => void }): JSX.Element {
  const [left, setLeft] = useState(() => remainingSeconds(deadline, Date.now()));
  const [announcement, setAnnouncement] = useState('');
  const announced = useRef(new Set<number>());
  const expired = useRef(false);

  useEffect(() => {
    const tick = () => {
      const seconds = remainingSeconds(deadline, Date.now());
      setLeft(seconds);
      for (const mark of ANNOUNCE_AT) {
        if (seconds <= mark && seconds > mark - 60 && !announced.current.has(mark)) {
          announced.current.add(mark);
          setAnnouncement(`${mark / 60} minute${mark === 60 ? '' : 's'} left`);
        }
      }
      if (seconds === 0 && !expired.current) {
        expired.current = true;
        onExpire();
      }
    };
    tick();
    const id = window.setInterval(tick, 1000);
    return () => window.clearInterval(id);
  }, [deadline, onExpire]);

  return (
    <div className={`${styles.timer} ${left <= 300 ? styles.timerLow : ''}`}>
      <span className={styles.timerLabel}>Time left</span> <span className={styles.timerValue}>{formatDuration(left)}</span>
      <span className={styles.srOnly} aria-live="polite">{announcement}</span>
    </div>
  );
}
