import { computed, ComputedRef, defineComponent, inject, reactive, ref, useTemplateRef, VNode, watch } from 'vue';
import { useBusinessStore, useLoadBalancerStore } from '@/store';
import { IAuthSign } from '@/common/auth-service';

import { Container, Button, Switcher, Form, Tag, Input, Select, Message, Popover } from 'bkui-vue';
import { BkRadio, BkRadioGroup } from 'bkui-vue/lib/radio';
import { InfoLine, Share } from 'bkui-vue/lib/icon';
import CommonSideslider from '@/components/common-sideslider';
import {
  CUSTOM_CONTEXT_PLACEHOLDER,
  HEALTH_CHECK_DOC_URL,
  HEALTH_CHECK_LIMITS,
  HEALTH_CHECK_TIPS,
  HTTP_CODE_OPTIONS,
} from './constants';
import { decodeHttpCode, encodeHttpCode, getContextTypeHint, getHttpCodeHint, isIntegerInRange } from './utils';
import './index.scss';

const { Row, Col } = Container;
const { FormItem } = Form;
const { Option } = Select;

interface IHealthCheckFormItemOption {
  label: string;
  property: keyof typeof HEALTH_CHECK_TIPS;
  required?: boolean;
  span?: number;
  tip: string;
  hint?: string;
  content: () => VNode;
  isRender: boolean;
}

export default defineComponent({
  name: 'HealthCheckupPage',
  props: {
    detail: {
      required: true,
      type: Object,
    },
    getTargetGroupDetail: Function,
  },
  setup(props) {
    const clbOperationAuthSign = inject<ComputedRef<IAuthSign | IAuthSign[]>>('clbOperationAuthSign');
    const isOpen = computed(() => !!props.detail?.health_check?.health_switch);
    const loadbalancerStore = useLoadBalancerStore();
    const businessStore = useBusinessStore();
    const isSubmitLoading = ref(false);
    const healthDetailInfo = computed(() => [
      {
        label: '是否启用',
        value: () => (isOpen.value ? '已启用' : '未启用'),
      },
      {
        label: '健康探测源IP',
        value: () => {
          if (!isOpen.value) return '--';
          if (props.detail.health_check?.source_ip_type === 1) return '云专用探测 IP 段';
          if (props.detail.health_check?.source_ip_type === 0) return '负载均衡 VIP';
          return '--';
        },
      },
      {
        label: '检查方式',
        value: props.detail.health_check?.check_type || '--',
      },
      {
        label: '检查端口',
        value: props.detail.health_check?.check_port || '检测端口为后端RS端口',
      },
      {
        label: '检查选型',
        value: [
          `响应超时(${props.detail.health_check?.time_out}秒)`,
          `检查间隔(${props.detail.health_check?.interval_time}秒)`,
          `不健康阈值(${props.detail.health_check?.un_health_num}次)`,
          `健康阈值(${props.detail.health_check?.health_num}次)`,
        ],
      },
    ]);
    const isHealthCheckupConfigShow = ref(false);
    const getDefaultFormData = () => {
      return {
        health_switch: false,
        check_type: props.detail.protocol === 'UDP' ? 'PING' : 'TCP',
        check_port: '',
        time_out: 2,
        interval_time: 5,
        un_health_num: 3,
        health_num: 3,
        http_check_domain: '', // 域名
        http_check_path: '/', // 路径
        http_check_method: 'HEAD', // 请求方式
        http_code: [1, 2, 4, 8, 16], // 状态码检测
        http_version: 'HTTP/1.0', // 版本
        context_type: 'TEXT', // 输入格式
        send_context: '', // 检查请求
        recv_context: '', // 检查返回结果
        source_ip_type: 1, // 0（使用LB的VIP作为源IP），1（使用100.64网段IP作为源IP）
      };
    };
    const formRef = useTemplateRef<typeof Form>('form');
    const formData = reactive(getDefaultFormData());
    function resetFormData() {
      Object.assign(formData, getDefaultFormData());
    }

    const formRules = {
      check_port: [
        {
          required: true,
          message: '检查端口不能为空',
          trigger: 'blur',
        },
      ],
      http_code: [
        {
          validator: (value: unknown) => Array.isArray(value) && value.length > 0,
          message: '请至少选择一个 HTTP 状态码',
          trigger: 'change',
        },
      ],
      time_out: [
        {
          validator: (value: unknown) =>
            isIntegerInRange(value, HEALTH_CHECK_LIMITS.timeOut.min, HEALTH_CHECK_LIMITS.timeOut.max),
          message: `需在 ${HEALTH_CHECK_LIMITS.timeOut.min}-${HEALTH_CHECK_LIMITS.timeOut.max} 范围内`,
          trigger: 'change',
        },
      ],
      interval_time: [
        {
          validator: (value: unknown) =>
            isIntegerInRange(value, HEALTH_CHECK_LIMITS.intervalTime.min, HEALTH_CHECK_LIMITS.intervalTime.max),
          message: `需在 ${HEALTH_CHECK_LIMITS.intervalTime.min}-${HEALTH_CHECK_LIMITS.intervalTime.max} 范围内`,
          trigger: 'change',
        },
      ],
      un_health_num: [
        {
          validator: (value: unknown) =>
            isIntegerInRange(value, HEALTH_CHECK_LIMITS.unHealthNum.min, HEALTH_CHECK_LIMITS.unHealthNum.max),
          message: `需在 ${HEALTH_CHECK_LIMITS.unHealthNum.min}-${HEALTH_CHECK_LIMITS.unHealthNum.max} 范围内`,
          trigger: 'change',
        },
      ],
      health_num: [
        {
          validator: (value: unknown) =>
            isIntegerInRange(value, HEALTH_CHECK_LIMITS.healthNum.min, HEALTH_CHECK_LIMITS.healthNum.max),
          message: `需在 ${HEALTH_CHECK_LIMITS.healthNum.min}-${HEALTH_CHECK_LIMITS.healthNum.max} 范围内`,
          trigger: 'change',
        },
      ],
    };

    const formItemOptions = computed<Array<IHealthCheckFormItemOption | IHealthCheckFormItemOption[]>>(() => [
      {
        label: '是否启用',
        property: 'health_switch',
        tip: HEALTH_CHECK_TIPS.health_switch.icon,
        content: () => <Switcher v-model={formData.health_switch} theme='primary' />,
        isRender: true,
      },
      {
        label: '探测来源IP',
        property: 'source_ip_type',
        tip: HEALTH_CHECK_TIPS.source_ip_type.icon,
        hint: HEALTH_CHECK_TIPS.source_ip_type.hint,
        content: () => (
          <BkRadioGroup v-model={formData.source_ip_type} class='radio-groups'>
            <BkRadio label={1}>
              <div class='radio-item-wrap'>
                <div class='item-label'>
                  云专用探测 IP 段
                  <Tag class='ml12' theme='success'>
                    推荐
                  </Tag>
                </div>
                <div class='item-desc'>
                  腾讯云内网专用探测网段是100.64.0.0/10，非固定IP，安全组默认放通该网段。
                  <br />
                  后端服务器有iptables等其他安全策略时，需放通此网段
                </div>
              </div>
            </BkRadio>
            <BkRadio label={0}>
              <div class='radio-item-wrap'>
                <div class='item-label'>负载均衡 VIP</div>
                <div class='item-desc'>需同时在后端服务器安全组和iptables放通VIP地址</div>
              </div>
            </BkRadio>
          </BkRadioGroup>
        ),
        isRender: true,
      },
      {
        label: '检查方式',
        property: 'check_type',
        tip: HEALTH_CHECK_TIPS.check_type.icon,
        hint: HEALTH_CHECK_TIPS.check_type.hint,
        content: () => (
          <BkRadioGroup v-model={formData.check_type}>
            {!['UDP'].includes(props.detail.protocol) && (
              <>
                <BkRadio label='TCP'>TCP</BkRadio>
                <BkRadio label='HTTP'>HTTP</BkRadio>
              </>
            )}
            {['TCP', 'UDP'].includes(props.detail.protocol) && <BkRadio label='CUSTOM'>自定义</BkRadio>}
            {['UDP'].includes(props.detail.protocol) && <BkRadio label='PING'>PING</BkRadio>}
          </BkRadioGroup>
        ),
        isRender: true,
      },
      {
        label: '检查端口',
        property: 'check_port',
        required: true,
        tip: HEALTH_CHECK_TIPS.check_port.icon,
        hint: HEALTH_CHECK_TIPS.check_port.hint,
        content: () => <Input v-model={formData.check_port} placeholder={HEALTH_CHECK_TIPS.check_port.hint} />,
        isRender: ['TCP', 'UDP'].includes(props.detail.protocol) && !['PING'].includes(formData.check_type),
      },
      [
        {
          label: '检查域名',
          property: 'http_check_domain',
          span: 12,
          tip: HEALTH_CHECK_TIPS.http_check_domain.icon,
          content: () => <Input v-model={formData.http_check_domain} />,
          isRender: ['HTTP'].includes(formData.check_type),
        },
        {
          label: '检查路径',
          property: 'http_check_path',
          span: 12,
          tip: HEALTH_CHECK_TIPS.http_check_path.icon,
          content: () => <Input v-model={formData.http_check_path} />,
          isRender: ['HTTP'].includes(formData.check_type),
        },
      ],
      [
        {
          label: 'HTTP请求方式',
          property: 'http_check_method',
          span: 12,
          tip: HEALTH_CHECK_TIPS.http_check_method.icon,
          hint: HEALTH_CHECK_TIPS.http_check_method.hint,
          content: () => (
            <Select v-model={formData.http_check_method} clearable={false}>
              {['HEAD', 'GET'].map((v) => (
                <Option name={v} id={v} key={v} />
              ))}
            </Select>
          ),
          isRender: ['HTTP'].includes(formData.check_type),
        },
        {
          label: 'HTTP状态码检测',
          property: 'http_code',
          span: 12,
          tip: HEALTH_CHECK_TIPS.http_code.icon,
          hint: getHttpCodeHint(formData.http_code),
          content: () => (
            <Select v-model={formData.http_code} clearable={false} multiple multiple-mode='tag'>
              {HTTP_CODE_OPTIONS.map(({ name, id }) => (
                <Option name={name} id={id} key={id} />
              ))}
            </Select>
          ),
          isRender: ['HTTP'].includes(formData.check_type),
        },
      ],
      {
        label: 'HTTP版本',
        property: 'http_version',
        span: 12,
        tip: HEALTH_CHECK_TIPS.http_version.icon,
        hint: HEALTH_CHECK_TIPS.http_version.hint,
        content: () => (
          <Select v-model={formData.http_version} clearable={false}>
            {[
              {
                name: 'HTTP/1.0',
                id: 'HTTP/1.0',
              },
              {
                name: 'HTTP/1.1',
                id: 'HTTP/1.1',
              },
            ].map(({ name, id }) => (
              <Option name={name} id={id} key={id} />
            ))}
          </Select>
        ),
        isRender: props.detail.protocol === 'TCP' && formData.check_type === 'HTTP',
      },
      {
        label: '输入格式',
        property: 'context_type',
        span: 12,
        tip: HEALTH_CHECK_TIPS.context_type.icon,
        hint: getContextTypeHint(formData.context_type),
        content: () => (
          <Select v-model={formData.context_type} clearable={false}>
            {[
              {
                name: '十六进制',
                id: 'HEX',
              },
              {
                name: '文本',
                id: 'TEXT',
              },
            ].map(({ name, id }) => (
              <Option name={name} id={id} key={id} />
            ))}
          </Select>
        ),
        isRender: ['CUSTOM'].includes(formData.check_type),
      },
      {
        label: '检查请求',
        property: 'send_context',
        span: 12,
        tip: HEALTH_CHECK_TIPS.send_context.icon,
        content: () => (
          <Input v-model={formData.send_context} type={'textarea'} rows={3} placeholder={CUSTOM_CONTEXT_PLACEHOLDER} />
        ),
        isRender: ['CUSTOM'].includes(formData.check_type),
      },
      {
        label: '检查返回结果',
        property: 'recv_context',
        span: 12,
        tip: HEALTH_CHECK_TIPS.recv_context.icon,
        content: () => (
          <Input v-model={formData.recv_context} type={'textarea'} rows={3} placeholder={CUSTOM_CONTEXT_PLACEHOLDER} />
        ),
        isRender: ['CUSTOM'].includes(formData.check_type),
      },
      [
        {
          label: '响应超时',
          property: 'time_out',
          span: 12,
          tip: HEALTH_CHECK_TIPS.time_out.icon,
          hint: HEALTH_CHECK_TIPS.time_out.hint,
          content: () => (
            <Input
              v-model_number={formData.time_out}
              placeholder='0'
              type='number'
              min={HEALTH_CHECK_LIMITS.timeOut.min}
              max={HEALTH_CHECK_LIMITS.timeOut.max}
              suffix='秒'
            />
          ),
          isRender: true,
        },
        {
          label: '检查间隔',
          property: 'interval_time',
          span: 12,
          tip: HEALTH_CHECK_TIPS.interval_time.icon,
          hint: HEALTH_CHECK_TIPS.interval_time.hint,
          content: () => (
            <Input
              v-model_number={formData.interval_time}
              placeholder='0'
              type='number'
              min={HEALTH_CHECK_LIMITS.intervalTime.min}
              max={HEALTH_CHECK_LIMITS.intervalTime.max}
              suffix='秒'
            />
          ),
          isRender: true,
        },
      ],
      [
        {
          label: '不健康阈值',
          property: 'un_health_num',
          span: 12,
          tip: HEALTH_CHECK_TIPS.un_health_num.icon,
          hint: HEALTH_CHECK_TIPS.un_health_num.hint,
          content: () => (
            <Input
              v-model_number={formData.un_health_num}
              placeholder='0'
              type='number'
              min={HEALTH_CHECK_LIMITS.unHealthNum.min}
              max={HEALTH_CHECK_LIMITS.unHealthNum.max}
              suffix='次'
            />
          ),
          isRender: true,
        },
        {
          label: '健康阈值',
          property: 'health_num',
          span: 12,
          tip: HEALTH_CHECK_TIPS.health_num.icon,
          hint: HEALTH_CHECK_TIPS.health_num.hint,
          content: () => (
            <Input
              v-model_number={formData.health_num}
              placeholder='0'
              type='number'
              min={HEALTH_CHECK_LIMITS.healthNum.min}
              max={HEALTH_CHECK_LIMITS.healthNum.max}
              suffix='次'
            />
          ),
          isRender: true,
        },
      ],
    ]);

    const syncFormDataFromDetail = (detail?: Record<string, any>) => {
      const healthCheck = detail?.health_check;

      const keys = [
        'health_switch',
        'check_type',
        'check_port',
        'http_check_domain',
        'http_check_path',
        'http_check_method',
        'http_version',
        'context_type',
        'send_context',
        'recv_context',
        'time_out',
        'interval_time',
        'un_health_num',
        'health_num',
        'source_ip_type',
      ] as const;

      resetFormData();

      for (const key of keys) {
        formData[key] = healthCheck?.[key] ?? formData[key];
      }

      if (healthCheck?.http_code !== undefined && healthCheck?.http_code !== null) {
        const decoded = decodeHttpCode(healthCheck.http_code);
        if (decoded.length > 0) {
          formData.http_code = decoded;
        }
      }

      formData.health_switch = !!healthCheck?.health_switch;
    };

    watch(
      () => props.detail,
      (detail) => {
        if (isHealthCheckupConfigShow.value) {
          return;
        }
        syncFormDataFromDetail(detail);
        isSubmitLoading.value = false;
      },
      { immediate: true },
    );

    watch(
      () => formData.check_type,
      () => {
        if (isHealthCheckupConfigShow.value) {
          formRef.value?.clearValidate?.();
        }
      },
    );

    const handleOpenConfig = () => {
      syncFormDataFromDetail(props.detail);
      isHealthCheckupConfigShow.value = true;
    };

    const handleCloseConfig = () => {
      formRef.value?.clearValidate?.();
      syncFormDataFromDetail(props.detail);
    };

    const handleSubmit = async () => {
      if (formData.health_switch) {
        await formRef.value.validate();
      }
      isSubmitLoading.value = true;
      try {
        await businessStore.updateHealthCheck({
          id: loadbalancerStore.targetGroupId,
          health_check: !formData.health_switch
            ? { health_switch: formData.health_switch ? 1 : 0 }
            : {
                ...formData,
                health_switch: formData.health_switch ? 1 : 0,
                check_port: +formData.check_port,
                time_out: +formData.time_out,
                interval_time: +formData.interval_time,
                un_health_num: +formData.un_health_num,
                health_num: +formData.health_num,
                http_code: encodeHttpCode(formData.http_code),
              },
        });
        isHealthCheckupConfigShow.value = false;
        props.getTargetGroupDetail?.(loadbalancerStore.targetGroupId);
        Message({ theme: 'success', message: '编辑成功' });
      } finally {
        isSubmitLoading.value = false;
      }
    };

    const renderFormItem = (option: IHealthCheckFormItemOption, labelPosition?: 'top') => (
      <FormItem
        label={option.label}
        property={option.property}
        required={option.required}
        labelPosition={labelPosition}>
        {{
          labelAppend: () => (
            <Popover content={option.tip} placement='top' arrow maxWidth={320} extCls='hcm-tooltips-popover'>
              <span class='label-tip-trigger'>
                <InfoLine />
              </span>
            </Popover>
          ),
          default: () => (
            <>
              {option.content()}
              {option.hint && <div class='form-item-hint'>{option.hint}</div>}
            </>
          ),
        }}
      </FormItem>
    );

    return () => {
      const switchOption = formItemOptions.value[0] as IHealthCheckFormItemOption;
      return (
        <div class='health-checkup-page'>
          <hcm-auth class='fixed-operate-btn' sign={clbOperationAuthSign.value}>
            {{
              default: ({ noPerm }: { noPerm: boolean }) => (
                <Button outline theme='primary' disabled={noPerm} onClick={handleOpenConfig}>
                  配置
                </Button>
              ),
            }}
          </hcm-auth>

          <div class='detail-info-container'>
            {healthDetailInfo.value.map(({ label, value }) => {
              let valueVNode = null;
              if (typeof value === 'function') {
                valueVNode = value();
              } else {
                if (isOpen.value) {
                  if (Array.isArray(value)) {
                    valueVNode = value.map((v) => (
                      <>
                        {' '}
                        {v};<br />{' '}
                      </>
                    ));
                  } else {
                    valueVNode = value;
                  }
                } else {
                  valueVNode = '--';
                }
              }
              return (
                <div class='info-item'>
                  <span class='info-item-label'>{label}</span>
                  {':'}
                  <span class={`info-item-value${Array.isArray(value) ? ' multiline' : ''}`}>{valueVNode}</span>
                </div>
              );
            })}
          </div>
          <CommonSideslider
            class='health-checkup-config-sideslider'
            v-model:isShow={isHealthCheckupConfigShow.value}
            title='健康检查配置'
            onHandleSubmit={handleSubmit}
            isSubmitLoading={isSubmitLoading.value}
            handleClose={handleCloseConfig}
            width='640'>
            {{
              header: () => (
                <div class='health-checkup-sideslider-header'>
                  <span>健康检查配置</span>
                  <a class='config-doc-link' href={HEALTH_CHECK_DOC_URL} target='_blank' rel='noopener noreferrer'>
                    <Share class='config-doc-link-icon' />
                    <span>配置说明</span>
                  </a>
                </div>
              ),
              default: () => (
                <Form ref='form' formType='vertical' model={formData} rules={formRules}>
                  <Container margin={0}>
                    {formData.health_switch
                      ? formItemOptions.value.map((item) => (
                          <Row>
                            {Array.isArray(item)
                              ? item
                                  .filter(({ isRender }) => !!isRender)
                                  .map((colOption) => (
                                    <Col span={colOption.span}>{renderFormItem(colOption, 'top')}</Col>
                                  ))
                              : item.isRender && <Col span={24}>{renderFormItem(item)}</Col>}
                          </Row>
                        ))
                      : renderFormItem(switchOption)}
                  </Container>
                </Form>
              ),
            }}
          </CommonSideslider>
        </div>
      );
    };
  },
});
