import type { Disk } from '@/typings/resource-detail';

import { VendorEnum } from '@/common/constant';
import { timeFormatter } from '@/common/util';

export const formatDiskZone = (disk?: Disk) => {
  const zone = disk?.vendor === VendorEnum.AZURE ? disk.extension?.zones?.filter(Boolean).join('、') : disk?.zone;
  return zone || '--';
};

export const formatDiskBoolean = (value?: boolean | null) => {
  if (typeof value !== 'boolean') return '--';
  return value ? '是' : '否';
};

export const formatDiskExpiry = (value?: string) => (value?.startsWith('0000-00-00') ? '--' : timeFormatter(value));
