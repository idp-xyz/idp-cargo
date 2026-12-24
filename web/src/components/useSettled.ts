import { useEffect, useState } from 'react';

/** The value once it has stopped changing for a moment: a lookup asked when typing settles, not at each keystroke
 * (V2.184's recheck N1, V2.185's recheck N5). */
export function useSettled(value: string, ms = 600): string {
  const [settled, setSettled] = useState(value);
  useEffect(() => {
    const t = setTimeout(() => setSettled(value), ms);
    return () => clearTimeout(t);
  }, [value, ms]);
  return settled;
}
