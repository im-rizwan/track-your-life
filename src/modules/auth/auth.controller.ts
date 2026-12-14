import { Request, Response, NextFunction } from 'express';
import { AuthService } from './auth.service';
import { asyncHandler } from '../../core/utils/async-handler';
import { sendSuccess, sendCreated } from '../../core/utils/response';
import { RegisterDto } from './dto/register.dto';
import { LoginDto } from './dto/login.dto';
import { RefreshTokenDto } from './dto/refresh-token.dto';
import { VerifyEmailDto } from './dto/verify-email.dto';
import { ResendOtpDto } from './dto/resend-otp.dto';
import { ForgotPasswordDto } from './dto/forgot-password.dto';
import { ResetPasswordDto } from './dto/reset-password.dto';
import { DeleteAccountInitiateDto } from './dto/delete-account-initiate.dto';
import { DeleteAccountConfirmDto } from './dto/delete-account-confirm.dto';
import { VerifyResetOtpDto } from './dto/verify-reset-otp.dto';
import { ChangePasswordDto } from './dto/change-password.dto';
import { SessionMeta } from './types/auth.types';

// Client metadata stored with a session so the user can recognise their devices
const sessionMeta = (req: Request): SessionMeta => ({
  ipAddress: req.ip || req.socket.remoteAddress,
  userAgent: req.get('user-agent'),
});

export class AuthController {
  private service: AuthService;

  constructor() {
    this.service = new AuthService();
  }

  register = asyncHandler(async (req: Request, res: Response, _next: NextFunction) => {
    const data = req.body as RegisterDto;
    const result = await this.service.register(data);
    sendCreated(res, result, 'User registered successfully');
  });

  verifyEmail = asyncHandler(async (req: Request, res: Response, _next: NextFunction) => {
    const { email, otp } = req.body as VerifyEmailDto;
    const result = await this.service.verifyEmail(email, otp, sessionMeta(req));
    sendSuccess(res, result, 'Email verified successfully');
  });

  resendVerificationOtp = asyncHandler(async (req: Request, res: Response, _next: NextFunction) => {
    const { email } = req.body as ResendOtpDto;
    const result = await this.service.resendVerificationOtp(email);
    sendSuccess(res, result, 'Verification code sent');
  });

  login = asyncHandler(async (req: Request, res: Response, _next: NextFunction) => {
    const data = req.body as LoginDto;
    const { ipAddress, userAgent } = sessionMeta(req);
    const result = await this.service.login(data, ipAddress, userAgent);
    sendSuccess(res, result, 'Login successful');
  });

  refreshToken = asyncHandler(async (req: Request, res: Response, _next: NextFunction) => {
    const { refreshToken } = req.body as RefreshTokenDto;
    const tokens = await this.service.refreshAccessToken(refreshToken, sessionMeta(req));
    sendSuccess(res, tokens, 'Token refreshed successfully');
  });

  logout = asyncHandler(async (req: Request, res: Response, _next: NextFunction) => {
    const { refreshToken } = req.body as RefreshTokenDto;
    await this.service.logout(refreshToken);
    sendSuccess(res, null, 'Logout successful');
  });

  logoutAll = asyncHandler(async (req: Request, res: Response, _next: NextFunction) => {
    const userId = req.user?.id;
    if (!userId) {
      throw new Error('User not authenticated');
    }
    await this.service.logoutAll(userId);
    sendSuccess(res, null, 'Logged out from all devices');
  });

  me = asyncHandler(async (req: Request, res: Response, _next: NextFunction) => {
    sendSuccess(res, req.user, 'User profile retrieved');
  });

  forgotPassword = asyncHandler(async (req: Request, res: Response, _next: NextFunction) => {
    const { email } = req.body as ForgotPasswordDto;
    const result = await this.service.initiatePasswordReset(email);
    sendSuccess(res, result, 'Password reset code sent');
  });

  resendResetOtp = asyncHandler(async (req: Request, res: Response, _next: NextFunction) => {
    const { email } = req.body as ResendOtpDto;
    const result = await this.service.resendResetOtp(email);
    sendSuccess(res, result, 'Password reset code sent');
  });

  resetPassword = asyncHandler(async (req: Request, res: Response, _next: NextFunction) => {
    const body = req.body as ResetPasswordDto;
    const result = await this.service.resetPassword(body, sessionMeta(req));
    sendSuccess(res, result, 'Password reset successful');
  });

  verifyResetOtp = asyncHandler(async (req: Request, res: Response, _next: NextFunction) => {
    const { email, otp } = req.body as VerifyResetOtpDto;
    const result = await this.service.verifyResetOtp(email, otp);
    sendSuccess(res, result, 'Code verified');
  });

  changePassword = asyncHandler(async (req: Request, res: Response, _next: NextFunction) => {
    const userId = req.user?.id;
    if (!userId) {
      throw new Error('User not authenticated');
    }
    const { currentPassword, newPassword } = req.body as ChangePasswordDto;
    const result = await this.service.changePassword(
      userId,
      currentPassword,
      newPassword,
      sessionMeta(req)
    );
    sendSuccess(res, result, 'Password changed successfully');
  });

  listSessions = asyncHandler(async (req: Request, res: Response, _next: NextFunction) => {
    const userId = req.user?.id;
    if (!userId) {
      throw new Error('User not authenticated');
    }
    const sessions = await this.service.listSessions(userId, req.sessionId);
    sendSuccess(res, sessions, 'Sessions retrieved');
  });

  revokeSession = asyncHandler(async (req: Request, res: Response, _next: NextFunction) => {
    const userId = req.user?.id;
    if (!userId) {
      throw new Error('User not authenticated');
    }
    await this.service.revokeSession(userId, req.params.id as string);
    sendSuccess(res, null, 'Session signed out');
  });

  deleteAccountInitiate = asyncHandler(async (req: Request, res: Response, _next: NextFunction) => {
    const userId = req.user?.id;
    if (!userId) {
      throw new Error('User not authenticated');
    }
    const { password } = req.body as DeleteAccountInitiateDto;
    const result = await this.service.initiateAccountDeletion(userId, password);
    sendSuccess(res, result, 'Account deletion initiated');
  });

  deleteAccountConfirm = asyncHandler(async (req: Request, res: Response, _next: NextFunction) => {
    const userId = req.user?.id;
    if (!userId) {
      throw new Error('User not authenticated');
    }
    const { otp } = req.body as DeleteAccountConfirmDto;
    const result = await this.service.confirmAccountDeletion(userId, otp);
    sendSuccess(res, result, 'Account deleted successfully');
  });
}
