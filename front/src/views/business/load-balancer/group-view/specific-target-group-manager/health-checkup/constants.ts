export const HEALTH_CHECK_DOC_URL = 'https://cloud.tencent.com/document/product/214/6097?from_cn_redirect=1';

export const HTTP_CODE_OPTIONS = [
  { name: '1xx', id: 1 },
  { name: '2xx', id: 2 },
  { name: '3xx', id: 4 },
  { name: '4xx', id: 8 },
  { name: '5xx', id: 16 },
] as const;

export const VALID_HTTP_CODES = HTTP_CODE_OPTIONS.map(({ id }) => id);

export const HEALTH_CHECK_LIMITS = {
  timeOut: { min: 2, max: 60 },
  intervalTime: { min: 2, max: 300 },
  unHealthNum: { min: 2, max: 10 },
  healthNum: { min: 2, max: 10 },
} as const;

export const CUSTOM_CONTEXT_PLACEHOLDER = '最大长度限制为500个字符';

export const CUSTOM_CONTEXT_HINTS = {
  TEXT: '只允许 ASCII 可见字符',
  HEX: '十六进制仅允许 0-9、A-F，且长度须为偶数位',
} as const;

export const HEALTH_CHECK_TIPS = {
  health_switch: {
    icon: '开启后 CLB 定期探测后端 RS，异常实例自动停止转发流量、恢复后自动重新转发；关闭时向所有 RS 转发流量（包括异常实例），可能导致请求失败，建议开启。',
  },
  source_ip_type: {
    icon: '健康检查探测请求的源 IP。云专用探测 IP 段为 100.64.0.0/10，安全组默认放通；选负载均衡 VIP 时需在后端安全组与 iptables 同时放通 VIP 地址。',
    hint: '探测源 IP 未放通会被拦截，导致后端被误判为异常',
  },
  check_type: {
    icon: '判定后端健康的方式：TCP 通过 SYN 三次握手确认端口是否正常监听；HTTP 依据请求返回的 HTTP 状态码判定；自定义按「检查请求/返回结果」匹配判定；PING 用 ICMP ECHO 探测。',
    hint: '选错方式会导致探测结果与业务真实状态不一致',
  },
  check_port: {
    icon: '健康检查探测的目标端口，端口范围 1-65535；端口未监听会使探测失败并摘除该 RS。',
    hint: '默认为后端服务器端口',
  },
  http_check_domain: {
    icon: "只支持字母、数字、'-'、'_'、'.'，默认无 Host 字段",
  },
  http_check_path: {
    icon: "默认检查后端服务器的根目录，需以 '/' 开头，最大长度限制为200个字符，支持字母、数字、'_'、'-'、'.'、'/'、'='、'?'",
  },
  http_check_method: {
    icon: '默认使用 HEAD 方法，服务器仅返回 HTTP 头部信息，可降低后端开销、提升请求效率，对应后端服务需支持 HEAD；若后端仅支持 GET，可切换为 GET 方法。详见「配置说明」',
    hint: '可选 HEAD / GET',
  },
  http_code: {
    icon: '当后端服务器返回码为所选项时，认为后端服务器健康状态正常',
    hint: '当状态码为所选项时，认为后端服务器存活',
  },
  http_version: {
    icon: '后端服务的 HTTP 版本',
    hint: '可选 HTTP/1.0、HTTP/1.1',
  },
  context_type: {
    icon: '自定义探测中「检查请求 / 检查返回结果」内容的编码方式：十六进制或文本。',
    hint: CUSTOM_CONTEXT_HINTS.TEXT,
  },
  send_context: {
    icon: '自定义健康检查请求时，建议同时配置检查返回结果',
  },
  recv_context: {
    icon: '期望后端返回的匹配内容；返回内容不一致或在响应超时内未收到响应，即判定健康检查失败。',
  },
  time_out: {
    icon: '单次探测的最大等待时间，超时即记一次失败。取值越大，异常发现越慢；四层需小于检查间隔。',
    hint: '可配范围 2-60 秒，默认 2 秒；四层需小于检查间隔',
  },
  interval_time: {
    icon: '两次健康检查之间的间隔。间隔越小发现异常越快，但后端收到的探测请求越频繁。',
    hint: '可配范围 2-300 秒，默认 5 秒',
  },
  un_health_num: {
    icon: '连续 n 次探测失败才判定为异常并停止转发流量。值越大越不易误判，但摘除异常实例越慢。',
    hint: '可配范围 2-10 次，默认 3 次；值越大摘除越慢',
  },
  health_num: {
    icon: '连续 n 次探测成功才判定为健康并恢复转发流量。值越大恢复越慢，但可避免抖动。',
    hint: '可配范围 2-10 次，默认 3 次；值越大恢复越慢',
  },
} as const;
