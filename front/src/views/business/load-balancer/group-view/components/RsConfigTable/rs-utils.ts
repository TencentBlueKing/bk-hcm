let rsRowUid = 0;

export const createRsRowKey = (baseId = ''): string => {
  rsRowUid += 1;
  return `rs_${rsRowUid}_${baseId}`;
};

export const getRsRowKey = (item: any): string => item?._rowKey || item?.id || '';

const getPrimaryPrivateIp = (item: any): string =>
  item?.ip ||
  item?.private_ip_address?.[0] ||
  item?.private_ipv4_addresses?.[0] ||
  item?.private_ipv6_addresses?.[0] ||
  '';

export const isSameRsHost = (a: any, b: any): boolean => {
  if (!a || !b) return false;

  const instIdA = a.isNew ? a.id : a.inst_id;
  const instIdB = b.isNew ? b.id : b.inst_id;
  if (instIdA && instIdB) {
    return instIdA === instIdB;
  }

  const cloudIdA = a.cloud_inst_id || a.cloud_id;
  const cloudIdB = b.cloud_inst_id || b.cloud_id;
  if (cloudIdA && cloudIdB) {
    return cloudIdA === cloudIdB;
  }

  const ipA = getPrimaryPrivateIp(a);
  const ipB = getPrimaryPrivateIp(b);
  if (ipA && ipB) {
    return ipA === ipB;
  }

  return false;
};

const normalizePort = (port: number | string | null | undefined): number | null => {
  if (port === '' || port === null || port === undefined) return null;
  const num = Number(port);
  return Number.isNaN(num) ? null : num;
};

export const hasDuplicateHostPort = (rsList: any[] = [], currentRow: any, currentPort?: number | string): boolean => {
  const targetPort = normalizePort(currentPort !== undefined ? currentPort : currentRow?.port);
  if (targetPort === null) return false;

  const currentRowKey = getRsRowKey(currentRow);
  return rsList.some(
    (item) =>
      getRsRowKey(item) !== currentRowKey && isSameRsHost(item, currentRow) && normalizePort(item?.port) === targetPort,
  );
};

export const getSameHostPortFields = (rsList: any[] = [], targetRow: any, fieldPrefix = 'rs_list'): string[] =>
  rsList.reduce<string[]>((fields, item, index) => {
    if (isSameRsHost(item, targetRow)) {
      fields.push(`${fieldPrefix}.${index}.port`);
    }
    return fields;
  }, []);

export const scrollToFirstFormError = (formInstance: any) => {
  const formEl: HTMLElement | undefined = formInstance?.$el;
  const firstErrorEl = formEl?.querySelector<HTMLElement>('.bk-form-item.is-error');
  if (!firstErrorEl) return;
  const scrollTarget = firstErrorEl.closest<HTMLElement>('tr') || firstErrorEl;
  scrollTarget.scrollIntoView({ behavior: 'smooth', block: 'center', inline: 'nearest' });
  const inputEl = firstErrorEl.querySelector<HTMLInputElement>('input:not(:disabled)');
  inputEl?.focus({ preventScroll: true });
};
