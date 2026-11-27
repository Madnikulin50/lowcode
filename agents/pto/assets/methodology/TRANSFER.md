# Карта переноса Kimi

Версия: INZH-RULES-2026.10-03.2. SHA-256: `4a796f450ab4aa8bd3c901d57a9ca3cb4e9ec8ba2a97c15dae60881eed0080c9`.

Промпты СС, ЭОМ и ОКН сохранены полностью. У каждой записи — точный фрагмент, ответственное лицо и этапы применения. Это реестр требований, включая заголовки и справочные таблицы; 240 записей не означают 240 независимых исполняемых формул.

## Этапы

| Этап | Исполнитель | Записей (все направления) |
|---|---|---|
| Комплект | intake | 6 |
| Опись | inventory | 33 |
| Подготовка | extraction | 10 |
| Разбор ПД | extractor-a | 105 |
| Сверка | verifier-b | 65 |
| Передача в ВОР | verifier-b | 41 |
| Составление ВОР | vor-agent | 92 |
| Подбор цен | pricing | 84 |
| Расчёт | estimation | 36 |
| Проверка КП | chief | 204 |
| Выпуск КП | chief | 63 |

## Проверка переноса

| Раздел | Записей | Содержательных символов | Покрытие |
|---|---:|---:|---:|
| СС | 51 | 3301/3301 | 100% |
| ЭОМ | 48 | 4097/4097 | 100% |
| ОКН | 135 | 13791/13791 | 100% |

## Границы проверок

Код проверяет версии, наличие результатов по каждому правилу, полноту файлов и страниц, ссылок строк, формулы, повторные операции, объектное покрытие ПНР, даты и источники цен, арифметику ОКН. Агент проверяет содержательные требования — состав работ, инженерные ограничения, соответствие исходнику и допустимость технологии. Артефакт pass не заменяет независимую проверку B. Модели и чтение ПД пока не подключены.

СС и ЭОМ заканчиваются ВОР в нормо-часах; для денежного КП требуется отдельная политика. Параметры ОКН взяты из исходника и не применяются автоматически к другим разделам. Все нерешённые вопросы ниже блокируют базовый выпуск, но не требуют постоянного ручного выбора каждого материала.

## Вопросы методики

| ID | Вопрос | Решение / предложение |
|---|---|---|
| REMARK-PLACEMENT | Размещение замечаний СС и ЭОМ | Утверждено: работы учитываются один раз в соответствующих разделах; раздел 5 содержит только ссылки. |
| NORM-AS-PRICE | ОКН 2.4 разрешает сравнение; 2.5 и 5.1 предлагают источник внешней расценки. | Нужна отдельная политика расчёта денежной цены. Нормативный код не является ценой. |
| PRICE-VALIDITY | Базовые цены датированы 03.07.2026; разрешено использование без проверки и требуется актуальность. | Срок пригодности и обновление используемых позиций задаются политикой компании. |
| NOT-FOUND-DISCONTINUED | Отсутствие в поиске отождествляется со снятием с производства. | Не найдено предложение; снятие с производства требует отдельного подтверждения. |
| DEVIATION-BASE | Порог 5 процентов не определяет знаменатель и поведение при нуле. | Предлагается проектный объём как база; при нуле отдельное расхождение; значимые противоречия не зависят от порога. |
| DRAFT-POLICY | СС и ЭОМ допускают черновик; ОКН останавливается при недостатке данных. | Подтверждённые строки можно готовить; неизвестные величины не считать; базовый выпуск блокируется. |
| EOM-SOURCE-VERSION | Имена v2.1 и v3.1 расходятся с внутренними 2.0 и 3.0. | Утверждённая редакция определяется документом и SHA-256. |
| COMMERCIAL-POLICY | Промпты СС и ЭОМ заканчиваются ВОР в нормо-часах. | Нужны стоимость нормо-часа, состав расходов и налоговый режим; параметры ОКН не наследуются. |
| TECHNOLOGY-APPROVAL | ОКН требует подтверждения проектировщиком; скрытые работы СС и ЭОМ — обоснования. | Сохранять происхождение и согласование каждого дополнения. |

## Полная карта записей

| Правило | Раздел | Основной этап | Исполнитель | Исходный блок и диапазон |
|---|---|---|---|---|
| COMMON-SOURCE-01 | Общие | validation | chief | Общий регламент |
| COMMON-MISSING-01 | Общие | validation | chief | Общий регламент |
| COMMON-MATH-01 | Общие | validation | chief | Общий регламент |
| COMMON-EXCEPTION-01 | Общие | validation | chief | Общий регламент |
| COMMON-VERSION-01 | Общие | validation | chief | Общий регламент |
| COMMON-COVERAGE-01 | Общие | validation | chief | Общий регламент |
| SS-P001-01 | СС | engineering | extractor-a | ss: блок 1, 0–203 |
| SS-P002-01 | СС | quantities | vor-agent | ss: блок 2, 205–604 |
| SS-P003-01 | СС | inventory | inventory | ss: блок 3, 606–660 |
| SS-P003-02 | СС | inventory | inventory | ss: блок 3, 660–679 |
| SS-P003-03 | СС | inventory | inventory | ss: блок 3, 679–713 |
| SS-P003-04 | СС | inventory | inventory | ss: блок 3, 713–764 |
| SS-P003-05 | СС | inventory | inventory | ss: блок 3, 764–804 |
| SS-P003-06 | СС | inventory | inventory | ss: блок 3, 804–829 |
| SS-P003-07 | СС | inventory | inventory | ss: блок 3, 829–859 |
| SS-P003-08 | СС | inventory | inventory | ss: блок 3, 859–887 |
| SS-P003-09 | СС | inventory | inventory | ss: блок 3, 887–917 |
| SS-P003-10 | СС | inventory | inventory | ss: блок 3, 917–968 |
| SS-P003-11 | СС | inventory | inventory | ss: блок 3, 968–1004 |
| SS-P003-12 | СС | inventory | inventory | ss: блок 3, 1004–1034 |
| SS-P004-01 | СС | handoff | verifier-b | ss: блок 4, 1036–1056 |
| SS-P004-02 | СС | handoff | verifier-b | ss: блок 4, 1056–1129 |
| SS-P004-03 | СС | handoff | verifier-b | ss: блок 4, 1129–1170 |
| SS-P004-04 | СС | handoff | verifier-b | ss: блок 4, 1170–1200 |
| SS-P005-01 | СС | quantities | vor-agent | ss: блок 5, 1202–1235 |
| SS-P005-02 | СС | quantities | vor-agent | ss: блок 5, 1235–1282 |
| SS-P005-03 | СС | quantities | vor-agent | ss: блок 5, 1282–1400 |
| SS-P005-04 | СС | quantities | vor-agent | ss: блок 5, 1400–1443 |
| SS-P005-05 | СС | quantities | vor-agent | ss: блок 5, 1443–1482 |
| SS-P005-06 | СС | quantities | vor-agent | ss: блок 5, 1482–1496 |
| SS-P005-07 | СС | quantities | vor-agent | ss: блок 5, 1496–1630 |
| SS-P005-08 | СС | quantities | vor-agent | ss: блок 5, 1630–2280 |
| SS-P005-09 | СС | quantities | vor-agent | ss: блок 5, 2280–2319 |
| SS-P006-01 | СС | quantities | vor-agent | ss: блок 6, 2321–2341 |
| SS-QTY-01 | СС | quantities | vor-agent | ss: блок 6, 2341–2383 |
| SS-QTY-02 | СС | quantities | vor-agent | ss: блок 6, 2383–2413 |
| SS-QTY-03 | СС | quantities | vor-agent | ss: блок 6, 2413–2450 |
| SS-QTY-04 | СС | quantities | vor-agent | ss: блок 6, 2450–2491 |
| SS-QTY-05 | СС | quantities | vor-agent | ss: блок 6, 2491–2527 |
| SS-QTY-06 | СС | quantities | vor-agent | ss: блок 6, 2527–2571 |
| SS-QTY-07 | СС | quantities | vor-agent | ss: блок 6, 2571–2622 |
| SS-QTY-08 | СС | quantities | vor-agent | ss: блок 6, 2622–2717 |
| SS-QTY-09 | СС | quantities | vor-agent | ss: блок 6, 2717–2767 |
| SS-QTY-10 | СС | quantities | vor-agent | ss: блок 6, 2767–2808 |
| SS-QTY-11 | СС | quantities | vor-agent | ss: блок 6, 2808–2893 |
| SS-QTY-12 | СС | quantities | vor-agent | ss: блок 6, 2893–2973 |
| SS-QTY-13 | СС | quantities | vor-agent | ss: блок 6, 2973–3069 |
| SS-QTY-14 | СС | quantities | vor-agent | ss: блок 6, 3069–3145 |
| SS-QTY-15 | СС | quantities | vor-agent | ss: блок 6, 3145–3224 |
| SS-P007-01 | СС | quotation | chief | ss: блок 7, 3226–3440 |
| SS-P007-02 | СС | quotation | chief | ss: блок 7, 3440–3480 |
| SS-P007-03 | СС | quotation | chief | ss: блок 7, 3480–3510 |
| SS-P007-04 | СС | quotation | chief | ss: блок 7, 3510–3631 |
| SS-P007-05 | СС | quotation | chief | ss: блок 7, 3631–3659 |
| SS-P008-01 | СС | validation | chief | ss: блок 8, 3661–3723 |
| SS-P008-02 | СС | validation | chief | ss: блок 8, 3723–3777 |
| SS-P008-03 | СС | validation | chief | ss: блок 8, 3777–3829 |
| EOM-P001-01 | ЭОМ | engineering | extractor-a | eom: блок 1, 0–203 |
| EOM-P002-01 | ЭОМ | quantities | vor-agent | eom: блок 2, 205–567 |
| EOM-P003-01 | ЭОМ | inventory | inventory | eom: блок 3, 569–633 |
| EOM-P003-02 | ЭОМ | inventory | inventory | eom: блок 3, 633–675 |
| EOM-P003-03 | ЭОМ | inventory | inventory | eom: блок 3, 675–754 |
| EOM-P003-04 | ЭОМ | inventory | inventory | eom: блок 3, 754–804 |
| EOM-P003-05 | ЭОМ | inventory | inventory | eom: блок 3, 804–830 |
| EOM-P003-06 | ЭОМ | inventory | inventory | eom: блок 3, 830–855 |
| EOM-P003-07 | ЭОМ | inventory | inventory | eom: блок 3, 855–904 |
| EOM-P003-08 | ЭОМ | inventory | inventory | eom: блок 3, 904–940 |
| EOM-P003-09 | ЭОМ | inventory | inventory | eom: блок 3, 940–990 |
| EOM-P003-10 | ЭОМ | inventory | inventory | eom: блок 3, 990–1021 |
| EOM-P003-11 | ЭОМ | inventory | inventory | eom: блок 3, 1021–1085 |
| EOM-P003-12 | ЭОМ | inventory | inventory | eom: блок 3, 1085–1118 |
| EOM-P004-01 | ЭОМ | handoff | verifier-b | eom: блок 4, 1120–1144 |
| EOM-P004-02 | ЭОМ | handoff | verifier-b | eom: блок 4, 1144–1230 |
| EOM-P004-03 | ЭОМ | handoff | verifier-b | eom: блок 4, 1230–1422 |
| EOM-P004-04 | ЭОМ | handoff | verifier-b | eom: блок 4, 1422–1540 |
| EOM-P005-01 | ЭОМ | quantities | vor-agent | eom: блок 5, 1542–1566 |
| EOM-P005-02 | ЭОМ | quantities | vor-agent | eom: блок 5, 1566–1884 |
| EOM-P005-03 | ЭОМ | quantities | vor-agent | eom: блок 5, 1884–2109 |
| EOM-P005-04 | ЭОМ | quantities | vor-agent | eom: блок 5, 2109–2289 |
| EOM-P005-05 | ЭОМ | quantities | vor-agent | eom: блок 5, 2289–2680 |
| EOM-P005-06 | ЭОМ | quantities | vor-agent | eom: блок 5, 2680–3238 |
| EOM-P005-07 | ЭОМ | quantities | vor-agent | eom: блок 5, 3238–3423 |
| EOM-P006-01 | ЭОМ | quantities | vor-agent | eom: блок 6, 3425–3445 |
| EOM-QTY-01 | ЭОМ | quantities | vor-agent | eom: блок 6, 3445–3497 |
| EOM-QTY-02 | ЭОМ | quantities | vor-agent | eom: блок 6, 3497–3530 |
| EOM-QTY-03 | ЭОМ | quantities | vor-agent | eom: блок 6, 3530–3561 |
| EOM-QTY-04 | ЭОМ | quantities | vor-agent | eom: блок 6, 3561–3592 |
| EOM-QTY-05 | ЭОМ | quantities | vor-agent | eom: блок 6, 3592–3628 |
| EOM-QTY-06 | ЭОМ | quantities | vor-agent | eom: блок 6, 3628–3672 |
| EOM-QTY-07 | ЭОМ | quantities | vor-agent | eom: блок 6, 3672–3723 |
| EOM-QTY-08 | ЭОМ | quantities | vor-agent | eom: блок 6, 3723–3771 |
| EOM-QTY-09 | ЭОМ | quantities | vor-agent | eom: блок 6, 3771–3818 |
| EOM-QTY-10 | ЭОМ | quantities | vor-agent | eom: блок 6, 3818–3869 |
| EOM-QTY-11 | ЭОМ | quantities | vor-agent | eom: блок 6, 3869–3911 |
| EOM-QTY-12 | ЭОМ | quantities | vor-agent | eom: блок 6, 3911–3952 |
| EOM-QTY-13 | ЭОМ | quantities | vor-agent | eom: блок 6, 3952–4053 |
| EOM-QTY-14 | ЭОМ | quantities | vor-agent | eom: блок 6, 4053–4143 |
| EOM-P007-01 | ЭОМ | quotation | chief | eom: блок 7, 4145–4382 |
| EOM-P007-02 | ЭОМ | quotation | chief | eom: блок 7, 4382–4422 |
| EOM-P007-03 | ЭОМ | quotation | chief | eom: блок 7, 4422–4466 |
| EOM-P007-04 | ЭОМ | quotation | chief | eom: блок 7, 4466–4555 |
| EOM-P007-05 | ЭОМ | quotation | chief | eom: блок 7, 4555–4583 |
| EOM-P008-01 | ЭОМ | validation | chief | eom: блок 8, 4585–4649 |
| EOM-P008-02 | ЭОМ | validation | chief | eom: блок 8, 4649–4701 |
| EOM-P008-03 | ЭОМ | validation | chief | eom: блок 8, 4701–4753 |
| OKN-P001-01 | ОКН | validation | chief | okn: блок 1, 0–52 |
| OKN-P002-01 | ОКН | validation | chief | okn: блок 2, 54–72 |
| OKN-P003-01 | ОКН | validation | chief | okn: блок 3, 74–510 |
| OKN-P004-01 | ОКН | validation | chief | okn: блок 4, 512–689 |
| OKN-P005-01 | ОКН | pricing | pricing | okn: блок 5, 691–722 |
| OKN-P006-01 | ОКН | pricing | pricing | okn: блок 6, 724–760 |
| OKN-P007-01 | ОКН | pricing | pricing | okn: блок 7, 762–936 |
| OKN-P008-01 | ОКН | pricing | pricing | okn: блок 8, 938–989 |
| OKN-P009-01 | ОКН | pricing | pricing | okn: блок 9, 991–1036 |
| OKN-P010-01 | ОКН | pricing | pricing | okn: блок 10, 1038–1076 |
| OKN-P011-01 | ОКН | pricing | pricing | okn: блок 11, 1078–1243 |
| OKN-P012-01 | ОКН | pricing | pricing | okn: блок 12, 1245–1352 |
| OKN-P013-01 | ОКН | pricing | pricing | okn: блок 13, 1354–1430 |
| OKN-P014-01 | ОКН | pricing | pricing | okn: блок 14, 1432–1467 |
| OKN-P015-01 | ОКН | pricing | pricing | okn: блок 15, 1469–1548 |
| OKN-P016-01 | ОКН | pricing | pricing | okn: блок 16, 1550–1592 |
| OKN-P017-01 | ОКН | pricing | pricing | okn: блок 17, 1594–1694 |
| OKN-P018-01 | ОКН | pricing | pricing | okn: блок 18, 1696–1794 |
| OKN-P019-01 | ОКН | pricing | pricing | okn: блок 19, 1796–1892 |
| OKN-P020-01 | ОКН | pricing | pricing | okn: блок 20, 1894–1975 |
| OKN-P021-01 | ОКН | pricing | pricing | okn: блок 21, 1977–2065 |
| OKN-P022-01 | ОКН | pricing | pricing | okn: блок 22, 2067–2160 |
| OKN-P023-01 | ОКН | pricing | pricing | okn: блок 23, 2162–2250 |
| OKN-P024-01 | ОКН | pricing | pricing | okn: блок 24, 2252–2328 |
| OKN-P025-01 | ОКН | pricing | pricing | okn: блок 25, 2330–2422 |
| OKN-P026-01 | ОКН | pricing | pricing | okn: блок 26, 2424–2471 |
| OKN-P027-01 | ОКН | pricing | pricing | okn: блок 27, 2473–2557 |
| OKN-P028-01 | ОКН | pricing | pricing | okn: блок 28, 2559–2644 |
| OKN-P029-01 | ОКН | pricing | pricing | okn: блок 29, 2646–2684 |
| OKN-P030-01 | ОКН | pricing | pricing | okn: блок 30, 2686–2733 |
| OKN-P031-01 | ОКН | pricing | pricing | okn: блок 31, 2735–2813 |
| OKN-P032-01 | ОКН | pricing | pricing | okn: блок 32, 2815–2868 |
| OKN-P033-01 | ОКН | pricing | pricing | okn: блок 33, 2870–2951 |
| OKN-P034-01 | ОКН | pricing | pricing | okn: блок 34, 2953–2990 |
| OKN-P035-01 | ОКН | pricing | pricing | okn: блок 35, 2992–3071 |
| OKN-P036-01 | ОКН | pricing | pricing | okn: блок 36, 3073–3150 |
| OKN-P037-01 | ОКН | pricing | pricing | okn: блок 37, 3152–3195 |
| OKN-P038-01 | ОКН | pricing | pricing | okn: блок 38, 3197–3267 |
| OKN-P039-01 | ОКН | pricing | pricing | okn: блок 39, 3269–3321 |
| OKN-P040-01 | ОКН | pricing | pricing | okn: блок 40, 3323–3362 |
| OKN-P041-01 | ОКН | pricing | pricing | okn: блок 41, 3364–3435 |
| OKN-P042-01 | ОКН | pricing | pricing | okn: блок 42, 3437–3486 |
| OKN-P043-01 | ОКН | pricing | pricing | okn: блок 43, 3488–3542 |
| OKN-P044-01 | ОКН | pricing | pricing | okn: блок 44, 3544–3599 |
| OKN-P045-01 | ОКН | pricing | pricing | okn: блок 45, 3601–3696 |
| OKN-P046-01 | ОКН | pricing | pricing | okn: блок 46, 3698–3783 |
| OKN-P047-01 | ОКН | pricing | pricing | okn: блок 47, 3785–3863 |
| OKN-P048-01 | ОКН | pricing | pricing | okn: блок 48, 3865–3929 |
| OKN-P049-01 | ОКН | pricing | pricing | okn: блок 49, 3931–4021 |
| OKN-P050-01 | ОКН | pricing | pricing | okn: блок 50, 4023–4075 |
| OKN-P051-01 | ОКН | pricing | pricing | okn: блок 51, 4077–4157 |
| OKN-P052-01 | ОКН | pricing | pricing | okn: блок 52, 4159–4309 |
| OKN-P053-01 | ОКН | pricing | pricing | okn: блок 53, 4311–4473 |
| OKN-P054-01 | ОКН | pricing | pricing | okn: блок 54, 4475–4616 |
| OKN-P055-01 | ОКН | pricing | pricing | okn: блок 55, 4618–5003 |
| OKN-P056-01 | ОКН | pricing | pricing | okn: блок 56, 5005–5095 |
| OKN-P057-01 | ОКН | pricing | pricing | okn: блок 57, 5097–5152 |
| OKN-P058-01 | ОКН | pricing | pricing | okn: блок 58, 5154–5288 |
| OKN-P059-01 | ОКН | pricing | pricing | okn: блок 59, 5290–5392 |
| OKN-P060-01 | ОКН | pricing | pricing | okn: блок 60, 5394–5573 |
| OKN-P061-01 | ОКН | engineering | extractor-a | okn: блок 61, 5575–5616 |
| OKN-P062-01 | ОКН | engineering | extractor-a | okn: блок 62, 5618–5683 |
| OKN-P063-01 | ОКН | inventory | inventory | okn: блок 63, 5685–5923 |
| OKN-P064-01 | ОКН | engineering | extractor-a | okn: блок 64, 5925–6261 |
| OKN-P065-01 | ОКН | reconciliation | verifier-b | okn: блок 65, 6263–6545 |
| OKN-P066-01 | ОКН | reconciliation | verifier-b | okn: блок 66, 6547–6617 |
| OKN-P067-01 | ОКН | reconciliation | verifier-b | okn: блок 67, 6619–6715 |
| OKN-P068-01 | ОКН | reconciliation | verifier-b | okn: блок 68, 6717–6773 |
| OKN-P069-01 | ОКН | reconciliation | verifier-b | okn: блок 69, 6775–6904 |
| OKN-P070-01 | ОКН | reconciliation | verifier-b | okn: блок 70, 6906–7043 |
| OKN-P071-01 | ОКН | reconciliation | verifier-b | okn: блок 71, 7045–7178 |
| OKN-P072-01 | ОКН | reconciliation | verifier-b | okn: блок 72, 7180–7298 |
| OKN-P073-01 | ОКН | reconciliation | verifier-b | okn: блок 73, 7300–7422 |
| OKN-P074-01 | ОКН | reconciliation | verifier-b | okn: блок 74, 7424–7569 |
| OKN-P075-01 | ОКН | reconciliation | verifier-b | okn: блок 75, 7571–7681 |
| OKN-P076-01 | ОКН | reconciliation | verifier-b | okn: блок 76, 7683–7819 |
| OKN-P077-01 | ОКН | reconciliation | verifier-b | okn: блок 77, 7821–7855 |
| OKN-P078-01 | ОКН | reconciliation | verifier-b | okn: блок 78, 7857–8205 |
| OKN-P079-01 | ОКН | engineering | extractor-a | okn: блок 79, 8207–8406 |
| OKN-P080-01 | ОКН | handoff | verifier-b | okn: блок 80, 8408–8675 |
| OKN-P081-01 | ОКН | quantities | vor-agent | okn: блок 81, 8677–8727 |
| OKN-P082-01 | ОКН | quantities | vor-agent | okn: блок 82, 8729–8998 |
| OKN-P083-01 | ОКН | quantities | vor-agent | okn: блок 83, 9000–9208 |
| OKN-P084-01 | ОКН | quantities | vor-agent | okn: блок 84, 9210–9414 |
| OKN-P085-01 | ОКН | quantities | vor-agent | okn: блок 85, 9416–9609 |
| OKN-P086-01 | ОКН | quantities | vor-agent | okn: блок 86, 9611–9657 |
| OKN-P087-01 | ОКН | quantities | vor-agent | okn: блок 87, 9659–9819 |
| OKN-P088-01 | ОКН | quantities | vor-agent | okn: блок 88, 9821–9939 |
| OKN-P089-01 | ОКН | pricing | pricing | okn: блок 89, 9941–9970 |
| OKN-P090-01 | ОКН | pricing | pricing | okn: блок 90, 9972–10003 |
| OKN-P091-01 | ОКН | pricing | pricing | okn: блок 91, 10005–10075 |
| OKN-P092-01 | ОКН | pricing | pricing | okn: блок 92, 10077–10132 |
| OKN-P093-01 | ОКН | pricing | pricing | okn: блок 93, 10134–10190 |
| OKN-P094-01 | ОКН | pricing | pricing | okn: блок 94, 10192–10311 |
| OKN-P095-01 | ОКН | pricing | pricing | okn: блок 95, 10313–10412 |
| OKN-P096-01 | ОКН | pricing | pricing | okn: блок 96, 10414–10600 |
| OKN-P097-01 | ОКН | quantities | vor-agent | okn: блок 97, 10602–10634 |
| OKN-P098-01 | ОКН | quantities | vor-agent | okn: блок 98, 10636–10920 |
| OKN-P099-01 | ОКН | quantities | vor-agent | okn: блок 99, 10922–11176 |
| OKN-P100-01 | ОКН | pricing | pricing | okn: блок 100, 11178–11227 |
| OKN-P101-01 | ОКН | pricing | pricing | okn: блок 101, 11229–11285 |
| OKN-P102-01 | ОКН | pricing | pricing | okn: блок 102, 11287–11396 |
| OKN-P103-01 | ОКН | pricing | pricing | okn: блок 103, 11398–11593 |
| OKN-P104-01 | ОКН | pricing | pricing | okn: блок 104, 11595–11834 |
| OKN-P105-01 | ОКН | pricing | pricing | okn: блок 105, 11836–12139 |
| OKN-P106-01 | ОКН | pricing | pricing | okn: блок 106, 12141–12329 |
| OKN-P107-01 | ОКН | pricing | pricing | okn: блок 107, 12331–12581 |
| OKN-P108-01 | ОКН | quotation | chief | okn: блок 108, 12583–12644 |
| OKN-P109-01 | ОКН | quotation | chief | okn: блок 109, 12646–12664 |
| OKN-P110-01 | ОКН | quotation | chief | okn: блок 110, 12666–12812 |
| OKN-P111-01 | ОКН | quotation | chief | okn: блок 111, 12814–12936 |
| OKN-P112-01 | ОКН | estimation | estimation | okn: блок 112, 12938–13009 |
| OKN-P113-01 | ОКН | estimation | estimation | okn: блок 113, 13011–13132 |
| OKN-P114-01 | ОКН | estimation | estimation | okn: блок 114, 13134–13197 |
| OKN-P115-01 | ОКН | estimation | estimation | okn: блок 115, 13199–13320 |
| OKN-P116-01 | ОКН | estimation | estimation | okn: блок 116, 13322–13360 |
| OKN-P117-01 | ОКН | quotation | chief | okn: блок 117, 13362–13580 |
| OKN-P118-01 | ОКН | quotation | chief | okn: блок 118, 13582–13776 |
| OKN-P119-01 | ОКН | quotation | chief | okn: блок 119, 13778–13960 |
| OKN-P120-01 | ОКН | validation | chief | okn: блок 120, 13962–14010 |
| OKN-P121-01 | ОКН | validation | chief | okn: блок 121, 14012–14341 |
| OKN-P122-01 | ОКН | validation | chief | okn: блок 122, 14343–14541 |
| OKN-P123-01 | ОКН | validation | chief | okn: блок 123, 14543–14730 |
| OKN-P124-01 | ОКН | validation | chief | okn: блок 124, 14732–15043 |
| OKN-P125-01 | ОКН | quotation | chief | okn: блок 125, 15045–15315 |
| OKN-P126-01 | ОКН | quotation | chief | okn: блок 126, 15317–15353 |
| OKN-P127-01 | ОКН | estimation | estimation | okn: блок 127, 15355–15528 |
| OKN-P128-01 | ОКН | estimation | estimation | okn: блок 128, 15530–15633 |
| OKN-P129-01 | ОКН | quantities | vor-agent | okn: блок 129, 15635–15744 |
| OKN-P130-01 | ОКН | quantities | vor-agent | okn: блок 130, 15746–15823 |
| OKN-P131-01 | ОКН | estimation | estimation | okn: блок 131, 15825–15893 |
| OKN-P132-01 | ОКН | quotation | chief | okn: блок 132, 15895–15989 |
| OKN-P133-01 | ОКН | quantities | vor-agent | okn: блок 133, 15991–16103 |
| OKN-P134-01 | ОКН | quotation | chief | okn: блок 134, 16105–16140 |
| OKN-P135-01 | ОКН | quotation | chief | okn: блок 135, 16142–16229 |

## Согласованное размещение замечаний

REMARK-PLACEMENT утверждён 3 октября 2026 года. В СС и ЭОМ работа учитывается один раз в соответствующем разделе. Раздел 5 — реестр ссылок remarkRegister, без количественных и денежных полей. ЗАКРЫТО-В ВОР означает учтено в ведомости, а не выполнено на объекте. Исходные тексты сохранены; решение находится в methodology/decisions/REMARK-PLACEMENT.json и передаётся в задания как уточнение с приоритетом над противоречащими фрагментами.

Проверки связывают исходные remarks, remarkIds расчётных строк и rowRefs реестра. Они отклоняют потерянные замечания, битые ссылки, расчётные строки раздела 5 и дополнительные начисления в реестре. Прежние снимки используют архив INZH-RULES-2026.10-03.1 и не получают новое решение автоматически. Осталось восемь нерешённых вопросов; методика в целом не утверждена, обработка ПД выключена.
