import { computed, defineComponent, isVNode, type VNode, PropType, ref } from 'vue';

import { OverflowTitle } from 'bkui-vue';
import { Share, Copy } from 'bkui-vue/lib/icon';
import RenderDetailEdit from '@/components/RenderDetailEdit';
import CopyToClipboard from '@/components/copy-to-clipboard/index.vue';

import './info-list.scss';
import { Field, FieldList } from './types';

const formatText = (value: unknown): string => {
  if (Array.isArray(value)) return value.length ? `${value.join(',')};` : '--';
  if (typeof value === 'boolean' || typeof value === 'number') return String(value);
  return typeof value === 'string' && value ? value : '--';
};

export default defineComponent({
  components: {
    Share,
    Copy,
  },

  props: {
    fields: Array as PropType<FieldList>,
    col: { type: Number, default: 2 },
    labelWidth: String,
    globalCopyable: { type: Boolean, default: false },
  },

  emits: ['change'],

  setup(props, { emit }) {
    const gridTemplateColumnsStyle = computed(() => `repeat(${props.col}, calc(${100 / props.col}% - 12px))`);
    // item 最大宽度至少需要减去 column-gap * (col - 1), 避免出现横向滚动条
    const itemMaxWidthBaseDecrement = computed(() => 12 * (props.col - 1));

    const handleBlur = async (val: any, key: string) => {
      emit('change', { [key]: val });
    };

    const editCompRefs = ref(new Map<string, any>());
    const handleEdit = (name: string) => {
      if (!name) return;
      editCompRefs.value.get(name).handleEdit();
    };

    return {
      gridTemplateColumnsStyle,
      itemMaxWidthBaseDecrement,
      handleBlur,
      handleEdit,
      editCompRefs,
    };
  },

  render() {
    // 渲染可编辑文本
    const renderEditTxt = (field: Field) => (
      <RenderDetailEdit
        ref={(el) => this.editCompRefs.set(field.name, el)}
        modelValue={field.value}
        fromType={field.type}
        needValidate={false}
        fromKey={field.prop}
        hideEdit={true}
        trim={field.trim}
        onChange={this.handleBlur}></RenderDetailEdit>
    );

    // 渲染链接
    const renderLink = (field: Field) => (
      <bk-link theme='primary' href={typeof field.link === 'function' ? field.link(field.value) : field.link}>
        {field.value}
      </bk-link>
    );

    // 渲染跳转
    const renderTxtBtn = (field: Field) => {
      return field.value ? (
        <bk-button text theme='primary' onClick={() => field.txtBtn(field.value)}>
          {field.value}
        </bk-button>
      ) : (
        '--'
      );
    };

    // 渲染方法
    const renderField = (field: Field, display: string | VNode) => {
      if (field.render) {
        return display;
      }
      if (field.link) {
        return renderLink(field);
      }
      if (field.edit) {
        return renderEditTxt(field);
      }
      if (field.txtBtn) {
        return renderTxtBtn(field);
      }
      return display;
    };

    return (
      <ul class='info-list-main g-scroller' style={{ gridTemplateColumns: this.gridTemplateColumnsStyle }}>
        {this.fields.map((field) => {
          const { name, value, cls, render, edit, copy, copyContent, tipsContent, showOverflowTips = true } = field;

          // copy配置的优先级：局部 > 全局
          const resultCopyable = copy ?? this.globalCopyable;

          const rendered = render ? render(value) : value;
          const display = isVNode(rendered) ? rendered : formatText(rendered);
          const content = renderField(field, display);
          const explicitCopy = typeof copyContent === 'function' ? copyContent(value) : copyContent;
          const copyValue = explicitCopy ?? rendered;
          const resultCopyContent = Array.isArray(copyValue) ? copyValue.join('\r') || '--' : formatText(copyValue);

          let operationBtnWidth = 0;
          if (resultCopyable) operationBtnWidth += 24;
          if (edit) operationBtnWidth += 24;
          const itemMaxWidth = `calc(100% - ${this.itemMaxWidthBaseDecrement}px)`;
          const valueMaxWidth = `calc(100% - ${parseFloat(this.labelWidth) + operationBtnWidth}px)`;

          const editIconRender = () => {
            if (!edit) return null;

            if (typeof field.getAuthSign === 'function') {
              return (
                <hcm-auth sign={field.getAuthSign()}>
                  {{
                    default: ({ noPerm }: { noPerm: boolean }) => (
                      <bk-button class='ml10' text disabled={noPerm} onClick={() => this.handleEdit(name)}>
                        <i class={['icon hcm-icon bkhcm-icon-bianji']} />
                      </bk-button>
                    ),
                  }}
                </hcm-auth>
              );
            }

            return <i class='icon hcm-icon bkhcm-icon-bianji edit-icon' onClick={() => this.handleEdit(name)} />;
          };

          return (
            <li class='info-list-item' style={{ maxWidth: itemMaxWidth }}>
              {tipsContent ? (
                <div class='item-label has-tips' style={{ width: this.labelWidth }}>
                  <span v-BkTooltips={{ content: tipsContent }}>{name}</span>
                </div>
              ) : (
                <span class='item-label' style={{ width: this.labelWidth }}>
                  {name}
                </span>
              )}
              <div
                class={['item-value', typeof cls === 'function' ? cls(value) : cls]}
                style={{ [showOverflowTips ? 'maxWidth' : 'width']: valueMaxWidth }}>
                {showOverflowTips ? (
                  <OverflowTitle class='full-width' type='tips' content={content}>
                    {content}
                  </OverflowTitle>
                ) : (
                  <div class='full-width'>{content}</div>
                )}
              </div>
              {editIconRender()}
              {resultCopyable && <CopyToClipboard class='copy-btn' content={resultCopyContent} />}
            </li>
          );
        })}
      </ul>
    );
  },
});
