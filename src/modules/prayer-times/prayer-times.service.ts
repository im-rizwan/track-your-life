import { PrayerTimesRepository } from './prayer-times.repository';
import { CalculationMode, ApiCalculationMethod, PrayerTimeSource } from '@prisma/client';
import {
  AppError,
  NotFoundError,
  BadRequestError,
  ServiceUnavailableError,
} from '../../core/errors/app-error';
import {
  DailyPrayerTimes,
  TodayPrayerTimes,
  PrayerTimesConfigData,
  AladhanTimingsResponse,
  ALADHAN_METHOD_MAP,
} from './types/prayer-times.types';
import { UpdateConfigDto } from './dto/update-config.dto';
import { UpdateAdjustmentsDto } from './dto/update-adjustments.dto';
import { UsersRepository } from '../users/users.repository';

export class PrayerTimesService {
  private repository: PrayerTimesRepository;
  private usersRepository: UsersRepository;
  private readonly ALADHAN_BASE_URL = 'https://api.aladhan.com/v1/timings';
  private readonly CACHE_VALIDITY_HOURS = 24;

  constructor() {
    this.repository = new PrayerTimesRepository();
    this.usersRepository = new UsersRepository();
  }

  // ============================================================================
  // CONFIGURATION METHODS
  // ============================================================================

  /**
   * Get user's prayer time configuration
   */
  async getConfig(userId: string): Promise<PrayerTimesConfigData> {
    const config = await this.repository.findConfigByUserId(userId);

    if (!config) {
      throw new NotFoundError(
        'Prayer times not configured. Please enable prayer times with location access.'
      );
    }

    return config;
  }

  /**
   * Update user's prayer time configuration
   */
  async updateConfig(userId: string, data: UpdateConfigDto): Promise<PrayerTimesConfigData> {
    // Verify user has location set (required for automatic mode)
    if (data.calculationMode === CalculationMode.AUTOMATIC) {
      const user = await this.usersRepository.findById(userId);
      if (user?.latitude == null || user?.longitude == null) {
        throw new BadRequestError(
          'Location is required for automatic prayer times. Please enable location access.'
        );
      }
    }

    // Check if config exists
    const existingConfig = await this.repository.findConfigByUserId(userId);

    let updatedConfig: PrayerTimesConfigData;

    if (!existingConfig) {
      // Create new configuration
      updatedConfig = await this.repository.createConfig({
        userId,
        calculationMode: data.calculationMode,
        apiMethod: data.apiMethod || ApiCalculationMethod.MWL,
      });

      // Update manual times if provided
      if (data.calculationMode === CalculationMode.MANUAL && data.manualTimes) {
        updatedConfig = await this.repository.updateConfig(userId, {
          manualFajr: data.manualTimes.fajr,
          manualZuhr: data.manualTimes.zuhr,
          manualAsr: data.manualTimes.asr,
          manualMaghrib: data.manualTimes.maghrib,
          manualIsha: data.manualTimes.isha,
        });
      }
    } else {
      // Update existing configuration
      const updateData: Partial<PrayerTimesConfigData> = {
        calculationMode: data.calculationMode,
      };

      if (data.calculationMode === CalculationMode.AUTOMATIC) {
        updateData.apiMethod = data.apiMethod || ApiCalculationMethod.MWL;
        // Clear manual times when switching to automatic
        updateData.manualFajr = null;
        updateData.manualZuhr = null;
        updateData.manualAsr = null;
        updateData.manualMaghrib = null;
        updateData.manualIsha = null;
      } else if (data.calculationMode === CalculationMode.MANUAL && data.manualTimes) {
        updateData.manualFajr = data.manualTimes.fajr;
        updateData.manualZuhr = data.manualTimes.zuhr;
        updateData.manualAsr = data.manualTimes.asr;
        updateData.manualMaghrib = data.manualTimes.maghrib;
        updateData.manualIsha = data.manualTimes.isha;
        // Clear API method when switching to manual
        updateData.apiMethod = null;
      }

      updatedConfig = await this.repository.updateConfig(userId, updateData);
    }

    // Clear cached prayer times when config changes significantly
    if (
      !existingConfig ||
      existingConfig.calculationMode !== data.calculationMode ||
      (existingConfig.calculationMode === CalculationMode.AUTOMATIC &&
        existingConfig.apiMethod !== data.apiMethod)
    ) {
      await this.repository.deleteCachedPrayerTimes(userId);
    }

    return updatedConfig;
  }

  /**
   * Update prayer time adjustments (only for automatic mode)
   */
  async updateAdjustments(
    userId: string,
    adjustments: UpdateAdjustmentsDto
  ): Promise<PrayerTimesConfigData> {
    const config = await this.repository.findConfigByUserId(userId);

    if (!config) {
      throw new NotFoundError('Prayer times configuration not found. Please configure first.');
    }

    if (config.calculationMode !== CalculationMode.AUTOMATIC) {
      throw new BadRequestError('Adjustments can only be applied in automatic prayer time mode.');
    }

    const updatedConfig = await this.repository.updateAdjustments(userId, adjustments);

    // Clear cache when adjustments change
    await this.repository.deleteCachedPrayerTimes(userId);

    return updatedConfig;
  }

  // ============================================================================
  // PRAYER TIMES RETRIEVAL
  // ============================================================================

  /**
   * Get today's prayer times for a user
   */
  async getTodaysPrayerTimes(userId: string): Promise<TodayPrayerTimes> {
    // Get configuration
    const config = await this.repository.findConfigByUserId(userId);

    if (!config) {
      throw new NotFoundError(
        'Prayer times not configured. Please enable prayer times with location access.'
      );
    }

    // Get today's date (user's local date)
    const user = await this.usersRepository.findById(userId);
    if (!user) {
      throw new NotFoundError('User not found');
    }

    const today = this.getTodayForUser(user.timezone);

    // Check if manual mode
    if (config.calculationMode === CalculationMode.MANUAL) {
      return this.withDayExtras(this.getManualPrayerTimes(config, today), userId, user, config);
    }

    // Automatic mode - check cache first
    const cachedTimes = await this.repository.findPrayerTimesByDate(userId, today);

    if (cachedTimes && this.isCacheValid(config.lastFetchedAt)) {
      return this.withDayExtras(this.fromCache(cachedTimes), userId, user, config);
    }

    try {
      const times = await this.fetchAndCachePrayerTimes(userId, user, config, today);
      return this.withDayExtras(times, userId, user, config);
    } catch (error) {
      // When the calculation service is down, today's older cached times beat
      // no times at all. They come back marked stale; with none cached, 503.
      // AppError pins its prototype to AppError, so check the status, not the subclass.
      if (cachedTimes && error instanceof AppError && error.statusCode === 503) {
        return this.withDayExtras(this.fromCache(cachedTimes), userId, user, config, true);
      }
      throw error;
    }
  }

  /**
   * Manually refresh prayer times (force API call)
   */
  async refreshPrayerTimes(userId: string): Promise<TodayPrayerTimes> {
    const config = await this.repository.findConfigByUserId(userId);

    if (!config) {
      throw new NotFoundError('Prayer times configuration not found.');
    }

    if (config.calculationMode === CalculationMode.MANUAL) {
      throw new BadRequestError('Manual prayer times cannot be refreshed from API.');
    }

    const user = await this.usersRepository.findById(userId);
    if (!user) {
      throw new NotFoundError('User not found');
    }

    const today = this.getTodayForUser(user.timezone);

    const times = await this.fetchAndCachePrayerTimes(userId, user, config, today);
    return this.withDayExtras(times, userId, user, config);
  }

  // ============================================================================
  // PRIVATE HELPER METHODS
  // ============================================================================

  /**
   * Add what the Today screen needs around today's times: tomorrow's Fajr,
   * the Friday Jumu'ah time and the time zone the times are in.
   */
  private async withDayExtras(
    times: DailyPrayerTimes,
    userId: string,
    user: { latitude: number | null; longitude: number | null; timezone: string | null },
    config: PrayerTimesConfigData,
    stale = false
  ): Promise<TodayPrayerTimes> {
    const today = new Date(times.date + 'T00:00:00.000Z');
    const isFriday = today.getUTCDay() === 5;
    return {
      ...times,
      tomorrowFajr: await this.getTomorrowFajr(userId, user, config, today),
      jumuah: isFriday ? times.zuhr : null,
      timezone: user.timezone,
      stale,
    };
  }

  /**
   * Tomorrow's Fajr. Manual times are the same every day; calculated times come
   * from tomorrow's cached row or one more call to the calculation service.
   * Returns null rather than failing today's times when it can't be had.
   */
  private async getTomorrowFajr(
    userId: string,
    user: { latitude: number | null; longitude: number | null; timezone: string | null },
    config: PrayerTimesConfigData,
    today: Date
  ): Promise<string | null> {
    if (config.calculationMode === CalculationMode.MANUAL) return config.manualFajr;

    const tomorrow = new Date(today);
    tomorrow.setUTCDate(tomorrow.getUTCDate() + 1);

    const cached = await this.repository.findPrayerTimesByDate(userId, tomorrow);
    if (cached && this.isCacheValid(cached.updatedAt)) return cached.fajr;

    try {
      return (await this.fetchAndCachePrayerTimes(userId, user, config, tomorrow)).fajr;
    } catch {
      return cached?.fajr ?? null;
    }
  }

  /**
   * Shape a cached row as today's times
   */
  private fromCache(cached: {
    date: Date;
    fajr: string;
    sunrise: string | null;
    zuhr: string;
    asr: string;
    maghrib: string;
    isha: string;
    source: PrayerTimeSource;
  }): DailyPrayerTimes {
    return {
      date: this.formatDate(cached.date),
      fajr: cached.fajr,
      zuhr: cached.zuhr,
      asr: cached.asr,
      maghrib: cached.maghrib,
      isha: cached.isha,
      sunrise: cached.sunrise,
      source: cached.source,
    };
  }

  /**
   * Get manual prayer times
   */
  private getManualPrayerTimes(config: PrayerTimesConfigData, date: Date): DailyPrayerTimes {
    if (
      !config.manualFajr ||
      !config.manualZuhr ||
      !config.manualAsr ||
      !config.manualMaghrib ||
      !config.manualIsha
    ) {
      throw new BadRequestError(
        'Manual prayer times are incomplete. Please configure all 5 prayer times.'
      );
    }

    return {
      date: this.formatDate(date),
      fajr: config.manualFajr,
      zuhr: config.manualZuhr,
      asr: config.manualAsr,
      maghrib: config.manualMaghrib,
      isha: config.manualIsha,
      sunrise: null,
      source: PrayerTimeSource.MANUAL,
    };
  }

  /**
   * Fetch prayer times from Aladhan API and cache them
   */
  private async fetchAndCachePrayerTimes(
    userId: string,
    user: { latitude: number | null; longitude: number | null; timezone: string | null },
    config: PrayerTimesConfigData,
    date: Date
  ): Promise<DailyPrayerTimes> {
    // Validate location
    if (user.latitude == null || user.longitude == null) {
      throw new BadRequestError('User location not set. Please enable location access.');
    }

    // Fetch from Aladhan API
    const prayerTimes = await this.fetchFromAladhan(
      user.latitude,
      user.longitude,
      config.apiMethod || ApiCalculationMethod.MWL,
      date
    );

    // Apply adjustments
    const adjustedTimes = this.applyAdjustments(prayerTimes, config);

    // Cache the result
    await this.repository.upsertPrayerTimes({
      userId,
      date,
      fajr: adjustedTimes.fajr,
      zuhr: adjustedTimes.zuhr,
      asr: adjustedTimes.asr,
      maghrib: adjustedTimes.maghrib,
      isha: adjustedTimes.isha,
      sunrise: prayerTimes.sunrise,
      source: PrayerTimeSource.API,
    });

    // Update last fetched timestamp
    await this.repository.updateLastFetched(userId);

    return {
      date: this.formatDate(date),
      ...adjustedTimes,
      sunrise: prayerTimes.sunrise,
      source: PrayerTimeSource.API,
    };
  }

  /**
   * Fetch prayer times from Aladhan API
   */
  private async fetchFromAladhan(
    latitude: number,
    longitude: number,
    method: ApiCalculationMethod,
    date: Date
  ): Promise<{
    fajr: string;
    sunrise: string;
    zuhr: string;
    asr: string;
    maghrib: string;
    isha: string;
  }> {
    const methodId = ALADHAN_METHOD_MAP[method];
    // Ask for the calendar day by name (DD-MM-YYYY), which Aladhan accepts.
    // A Unix timestamp of UTC midnight is a moment, not a day, and may be read
    // in the location's timezone, which west of UTC is the evening before.
    const day = [
      String(date.getUTCDate()).padStart(2, '0'),
      String(date.getUTCMonth() + 1).padStart(2, '0'),
      date.getUTCFullYear(),
    ].join('-');

    const url = `${this.ALADHAN_BASE_URL}/${day}?latitude=${latitude}&longitude=${longitude}&method=${methodId}`;

    try {
      const response = await fetch(url, {
        method: 'GET',
        headers: {
          Accept: 'application/json',
        },
      });

      if (!response.ok) {
        throw new Error(`Aladhan API returned status ${response.status}`);
      }

      const data = (await response.json()) as AladhanTimingsResponse;

      if (data.code !== 200 || data.status !== 'OK') {
        throw new Error(`Aladhan API error: ${data.status}`);
      }

      // Extract and format times (remove timezone suffix if present)
      const timings = data.data.timings;

      return {
        fajr: this.extractTime(timings.Fajr),
        sunrise: this.extractTime(timings.Sunrise),
        zuhr: this.extractTime(timings.Dhuhr),
        asr: this.extractTime(timings.Asr),
        maghrib: this.extractTime(timings.Maghrib),
        isha: this.extractTime(timings.Isha),
      };
    } catch (error) {
      console.error('Failed to fetch from Aladhan API:', {
        error: error instanceof Error ? error.message : error,
        latitude,
        longitude,
        method,
        date: this.formatDate(date),
      });

      throw new ServiceUnavailableError(
        'Unable to fetch prayer times from external service. Please try again later.'
      );
    }
  }

  /**
   * Extract time from Aladhan format (removes timezone suffix)
   */
  private extractTime(timeString: string): string {
    // Aladhan returns format like "05:30 (UTC)" or "05:30"
    return timeString.split(' ')[0];
  }

  /**
   * Apply user's adjustments to prayer times
   */
  private applyAdjustments(
    times: {
      fajr: string;
      zuhr: string;
      asr: string;
      maghrib: string;
      isha: string;
    },
    config: PrayerTimesConfigData
  ): {
    fajr: string;
    zuhr: string;
    asr: string;
    maghrib: string;
    isha: string;
  } {
    return {
      fajr: this.adjustTime(times.fajr, config.fajrAdjustment),
      zuhr: this.adjustTime(times.zuhr, config.zuhrAdjustment),
      asr: this.adjustTime(times.asr, config.asrAdjustment),
      maghrib: this.adjustTime(times.maghrib, config.maghribAdjustment),
      isha: this.adjustTime(times.isha, config.ishaAdjustment),
    };
  }

  /**
   * Adjust a time by adding/subtracting minutes
   */
  private adjustTime(timeStr: string, adjustmentMins: number): string {
    if (adjustmentMins === 0) return timeStr;

    // Plain minute arithmetic on a 24-hour clock. Going through a Date in the
    // server's local time broke on daylight-saving change days.
    const [hours, minutes] = timeStr.split(':').map(Number);
    const total = (((hours * 60 + minutes + adjustmentMins) % 1440) + 1440) % 1440;

    const adjustedHours = String(Math.floor(total / 60)).padStart(2, '0');
    const adjustedMinutes = String(total % 60).padStart(2, '0');

    return `${adjustedHours}:${adjustedMinutes}`;
  }

  /**
   * Check if cache is still valid
   */
  private isCacheValid(lastFetchedAt: Date | null): boolean {
    if (!lastFetchedAt) return false;

    const now = new Date();
    const hoursSinceLastFetch = (now.getTime() - lastFetchedAt.getTime()) / (1000 * 60 * 60);

    return hoursSinceLastFetch < this.CACHE_VALIDITY_HOURS;
  }

  /**
   * "Today" in the user's own local timezone, not the server's.
   *
   * The server runs on UTC; a naive `new Date(); setHours(0,0,0,0)` normalizes
   * to midnight in the server's timezone, not the user's. For any user whose
   * timezone is ahead of or behind the server's, there's a window every day
   * (up to ~14 hours) where that produces the wrong calendar date — meaning
   * prayer times get fetched, cached under, and served for the wrong day
   * entirely (the exact bug class already found and fixed for tracking-log
   * dates in common-schemas.ts). Falls back to server-UTC "today" only when
   * the user hasn't set a location yet (no timezone stored).
   */
  private getTodayForUser(timezone: string | null): Date {
    if (!timezone) {
      const fallback = new Date();
      fallback.setUTCHours(0, 0, 0, 0);
      return fallback;
    }

    try {
      // en-CA locale formats as YYYY-MM-DD, giving us the user's local
      // calendar date directly without manual offset arithmetic.
      const localDateStr = new Intl.DateTimeFormat('en-CA', { timeZone: timezone }).format(
        new Date()
      );
      const [year, month, day] = localDateStr.split('-').map(Number);
      return new Date(Date.UTC(year, month - 1, day));
    } catch (error) {
      console.error('Invalid stored timezone, falling back to server UTC date:', {
        error: error instanceof Error ? error.message : error,
        timezone,
      });
      const fallback = new Date();
      fallback.setUTCHours(0, 0, 0, 0);
      return fallback;
    }
  }

  /**
   * Format date to YYYY-MM-DD
   */
  private formatDate(date: Date): string {
    // UTC getters, not local: `date` values here are always UTC-midnight
    // representations of a calendar day (constructed via getTodayForUser, or
    // read back from a Postgres @db.Date column via Prisma, which also comes
    // back as UTC midnight). Using local getters would re-shift the date on
    // any server whose TZ isn't UTC.
    const year = date.getUTCFullYear();
    const month = String(date.getUTCMonth() + 1).padStart(2, '0');
    const day = String(date.getUTCDate()).padStart(2, '0');
    return `${year}-${month}-${day}`;
  }
}
