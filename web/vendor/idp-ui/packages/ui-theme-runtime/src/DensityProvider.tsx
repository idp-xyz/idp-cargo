import { createContext, useContext, useState, type ReactNode } from 'react';

export type ListDensity = 'comfortable' | 'compact';

interface DensityContextValue {
  density: ListDensity;
  toggleDensity: () => void;
}

const DensityContext = createContext<DensityContextValue>({
  density: 'compact',
  toggleDensity: () => {},
});

const STORAGE_KEY = 'idpxyz-density';

function storedDensity(): ListDensity {
  try {
    const saved = localStorage.getItem(STORAGE_KEY);
    return saved === 'comfortable' || saved === 'compact' ? saved : 'compact';
  } catch {
    return 'compact';
  }
}

/** The list density, kept on this machine (localStorage `idpxyz-density`) as the theme is: a preference, not data. */
export function DensityProvider({ children }: { children: ReactNode }) {
  const [density, setDensity] = useState<ListDensity>(storedDensity);
  const toggleDensity = () =>
    setDensity((d) => {
      const next = d === 'compact' ? 'comfortable' : 'compact';
      try {
        localStorage.setItem(STORAGE_KEY, next);
      } catch {
        // storage refused (private mode): the choice lasts for the page
      }
      return next;
    });
  return (
    <DensityContext.Provider value={{ density, toggleDensity }}>
      {children}
    </DensityContext.Provider>
  );
}

export function useDensity() {
  return useContext(DensityContext);
}
