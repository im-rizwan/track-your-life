export interface Surah {
  number: number;
  name: string;
  arabicName: string;
  /** English meaning of the name, e.g. "The Sovereignty" for Al-Mulk */
  meaning: string;
  /** Number of verses (ayahs) in the surah, Hafs count */
  verseCount: number;
  /** Juz where the surah starts */
  juzStart: number;
  /** Juz where the surah ends */
  juzEnd: number;
}

export interface Country {
  name: string;
  code: string;
}

export interface Juzz {
  number: number;
}

export interface ReferenceItem {
  id: string;
  name: string;
  label: string;
  sortOrder: number;
}
