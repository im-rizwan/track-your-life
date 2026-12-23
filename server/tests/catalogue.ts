/**
 * Compares internal/catalogue/catalogue.json with the lists in the old server's code. Run it at every
 * release while both servers exist, from the root of the repository:
 *
 *   npx tsx --env-file=tests/.env.test server/tests/catalogue.ts           says what differs
 *   npx tsx --env-file=tests/.env.test server/tests/catalogue.ts --write   writes the file again
 *
 * A key never changes, also when a name does: entries on people's phones hold the key.
 */
import { readFileSync, writeFileSync } from 'fs';
import { BUILT_IN_LISTS, REFERENCE_LOOKUPS } from '../../src/core/database/built-ins';
import { ReferenceService } from '../../src/modules/reference/reference.service';

const FILE = 'server/internal/catalogue/catalogue.json';

const PREFIX: Record<string, string> = {
  prayerLocation: 'location',
  otherPrayerType: 'prayer',
  dhikrType: 'dhikr',
  fastingType: 'fasting',
  charityType: 'charity',
  islamicStudySubject: 'subject',
  studyMode: 'mode',
  fitnessActivity: 'activity',
  nutritionFood: 'food',
  fitrahPractice: 'fitrah',
};

// Built-in items of the first release that are no longer offered. Old entries still show their names.
const RETIRED: Record<string, string[]> = {
  prayerLocation: ['Home (Jamaah)'],
  otherPrayerType: ['Eid'],
  islamicStudySubject: ['Fiqh', 'Islamic History'],
  studyMode: ['Online Course'],
  fitnessActivity: ['Horse Riding'],
  fitrahPractice: ['Ghusl'],
};

const slug = (name: string): string =>
  name
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, '_')
    .replace(/^_|_$/g, '');

async function build(version: number): Promise<object> {
  const reference = new ReferenceService();
  const lists = Object.entries(BUILT_IN_LISTS).map(([list, { items }]) => [
    list,
    [
      ...items.map(({ name, renamedFrom, ...rest }) => ({
        key: `${PREFIX[list]}.${slug(name)}`,
        name,
        ...rest,
        ...(renamedFrom ? { formerNames: renamedFrom } : {}),
      })),
      ...(RETIRED[list] ?? []).map((name) => ({
        key: `${PREFIX[list]}.${slug(name)}`,
        name,
        retired: true,
      })),
    ],
  ]);
  const choices = Object.entries(REFERENCE_LOOKUPS).map(([choice, { rows }]) => [
    choice,
    [...rows]
      .sort((a, b) => a.sortOrder - b.sortOrder)
      .map(({ name, label }) => ({ key: name, name: label })),
  ]);
  return {
    version,
    surahs: await reference.getSurahs(),
    juzz: await reference.getJuzz(),
    countries: await reference.getCountries(),
    choices: Object.fromEntries(choices),
    lists: Object.fromEntries(lists),
  };
}

async function main(): Promise<void> {
  const write = process.argv.includes('--write');
  let present = { version: 0 };
  try {
    present = JSON.parse(readFileSync(FILE, 'utf8'));
  } catch {
    if (!write) throw new Error(`${FILE} is missing`);
  }
  const same = JSON.stringify(await build(present.version)) === JSON.stringify(present);
  if (same) {
    console.log('the catalogue holds the same lists as the old server');
  } else if (write) {
    writeFileSync(FILE, JSON.stringify(await build(present.version + 1), null, 1) + '\n');
    console.log('written. Check that no key changed: git diff', FILE);
  } else {
    console.log('the catalogue differs from the old server');
    process.exitCode = 1;
  }
}

main();
