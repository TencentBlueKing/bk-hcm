import { CUSTOM_CONTEXT_HINTS, HEALTH_CHECK_TIPS, HTTP_CODE_OPTIONS, VALID_HTTP_CODES } from './constants';

export const decodeHttpCode = (code?: number | number[] | null): number[] => {
  if (Array.isArray(code)) {
    return VALID_HTTP_CODES.filter((bit) => code.includes(bit));
  }
  if (typeof code === 'number' && Number.isInteger(code) && code > 0) {
    return VALID_HTTP_CODES.filter((bit) => (code & bit) === bit);
  }
  return [];
};

export const encodeHttpCode = (codes?: number[] | number | null): number | undefined => {
  if (typeof codes === 'number' && Number.isInteger(codes) && codes > 0) {
    return codes;
  }
  if (!Array.isArray(codes) || codes.length === 0) {
    return undefined;
  }
  const mask = VALID_HTTP_CODES.reduce((acc, bit) => (codes.includes(bit) ? acc | bit : acc), 0);
  return mask > 0 ? mask : undefined;
};

export const getHttpCodeHint = (codes: number[]): string => {
  const selectedNames = HTTP_CODE_OPTIONS.filter(({ id }) => codes.includes(id)).map(({ name }) => name);
  if (selectedNames.length === 0) {
    return HEALTH_CHECK_TIPS.http_code.hint;
  }
  return `当状态码为 ${selectedNames.join(', ')} 时，认为后端服务器存活`;
};

export const getContextTypeHint = (contextType: string): string => {
  return contextType === 'HEX' ? CUSTOM_CONTEXT_HINTS.HEX : CUSTOM_CONTEXT_HINTS.TEXT;
};

export const isIntegerInRange = (value: unknown, min: number, max: number): boolean => {
  if (value === '' || value === null || value === undefined) {
    return false;
  }
  if (typeof value === 'string') {
    const trimmed = value.trim();
    if (!/^-?\d+$/.test(trimmed)) {
      return false;
    }
    const parsed = Number(trimmed);
    return Number.isInteger(parsed) && parsed >= min && parsed <= max;
  }
  if (typeof value === 'number') {
    return Number.isInteger(value) && value >= min && value <= max;
  }
  return false;
};
