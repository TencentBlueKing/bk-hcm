/*
 * TencentBlueKing is pleased to support the open source community by making
 * 蓝鲸智云 - 混合云管理平台 (BlueKing - Hybrid Cloud Management System) available.
 * Copyright (C) 2022 THL A29 Limited,
 * a Tencent company. All rights reserved.
 * Licensed under the MIT License (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at http://opensource.org/licenses/MIT
 * Unless required by applicable law or agreed to in writing,
 * software distributed under the License is distributed on
 * an "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND,
 * either express or implied. See the License for the
 * specific language governing permissions and limitations under the License.
 *
 * We undertake not to change the open source license (MIT license) applicable
 *
 * to the current version of the project delivered to anyone in the future.
 */

// Package maps map操作工具类
package maps

import "slices"

// MapMerge merge map, return new map.
func MapMerge[T any](m1 map[string]T, m2 map[string]T) map[string]T {
	result := make(map[string]T, len(m1))

	for key, value := range m1 {
		result[key] = value
	}

	for key, value := range m2 {
		result[key] = value
	}

	return result
}

// MapAppend append m2 to m1.
func MapAppend[T any](m1 map[string]T, m2 map[string]T) map[string]T {
	for key, value := range m2 {
		m1[key] = value
	}

	return m1
}

// FilterByValue 通过给定的filter函数过滤出符合条件的子map
func FilterByValue[K comparable, V any](m map[K]V, filter func(V) bool) map[K]V {
	subMap := map[K]V{}
	for k, v := range m {
		if filter(v) {
			subMap[k] = v
		}
	}
	return subMap
}

// Keys returns the keys of the map m.
// The keys will be in an indeterminate order.
func Keys[M ~map[K]V, K comparable, V any](m M) []K {
	r := make([]K, 0, len(m))
	for k := range m {
		r = append(r, k)
	}
	return r
}

// Values returns the values of the map m.
// The values will be in an indeterminate order.
func Values[M ~map[K]V, K comparable, V any](m M) []V {
	r := make([]V, 0, len(m))
	for _, v := range m {
		r = append(r, v)
	}
	return r
}

// Equal reports whether two maps contain the same key/value pairs.
// Values are compared using ==.
func Equal[M1, M2 ~map[K]V, K, V comparable](m1 M1, m2 M2) bool {
	if len(m1) != len(m2) {
		return false
	}
	for k, v1 := range m1 {
		if v2, ok := m2[k]; !ok || v1 != v2 {
			return false
		}
	}
	return true
}

// EqualFunc is like Equal, but compares values using eq.
// Keys are still compared with ==.
func EqualFunc[M1 ~map[K]V1, M2 ~map[K]V2, K comparable, V1, V2 any](m1 M1, m2 M2, eq func(V1, V2) bool) bool {
	if len(m1) != len(m2) {
		return false
	}
	for k, v1 := range m1 {
		if v2, ok := m2[k]; !ok || !eq(v1, v2) {
			return false
		}
	}
	return true
}

// Clear removes all entries from m, leaving it empty.
func Clear[M ~map[K]V, K comparable, V any](m M) {
	for k := range m {
		delete(m, k)
	}
}

// Clone returns a copy of m.  This is a shallow clone:
// the new keys and values are set using ordinary assignment.
func Clone[M ~map[K]V, K comparable, V any](m M) M {
	// Preserve nil in case it matters.
	if m == nil {
		return nil
	}
	r := make(M, len(m))
	for k, v := range m {
		r[k] = v
	}
	return r
}

// Copy copies all key/value pairs in src adding them to dst.
// When a key in src is already present in dst,
// the value in dst will be overwritten by the value associated
// with the key in src.
func Copy[M1 ~map[K]V, M2 ~map[K]V, K comparable, V any](dst M1, src M2) {
	for k, v := range src {
		dst[k] = v
	}
}

// DeleteFunc deletes any key/value pairs from m for which del returns true.
func DeleteFunc[M ~map[K]V, K comparable, V any](m M, del func(K, V) bool) {
	for k, v := range m {
		if del(k, v) {
			delete(m, k)
		}
	}
}

// DeepCopyMap 递归深拷贝 map[string]any 中的嵌套 map 和切片，保留 nil 语义。
func DeepCopyMap(src map[string]any) map[string]any {
	if src == nil {
		return nil
	}
	dst := make(map[string]any, len(src))
	for k, v := range src {
		dst[k] = DeepCopyAny(v)
	}
	return dst
}

// DeepCopyAny 递归深拷贝嵌套的 map 和切片，避免共享底层引用。
func DeepCopyAny(val any) any {
	switch v := val.(type) {
	case map[string]any:
		return DeepCopyMap(v)
	case map[string]string:
		return Clone(v)
	case []any:
		if v == nil {
			return nil
		}
		cp := make([]any, len(v))
		for i, item := range v {
			cp[i] = DeepCopyAny(item)
		}
		return cp
	case []map[string]any:
		if v == nil {
			return nil
		}
		cp := make([]map[string]any, len(v))
		for i, m := range v {
			cp[i] = DeepCopyMap(m)
		}
		return cp
	case []string:
		return slices.Clone(v)
	default:
		return val
	}
}
