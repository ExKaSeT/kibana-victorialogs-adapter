// Request expressions, fixtures and assertions from Elasticsearch 104cb8651ae6.
// Variant D preserves the original Elasticsearch corpus and changes only the
// candidate expectation for the case-sensitive text match.
export const candidateKqlIDs = { '20': { 'text_field: Bar': [] } };

export const upstreamKql = [
  { file: "10_kql_basic_query.yml",
    mappings: {"date_field":"date","text_field":"text","keyword_field":"keyword","integer_field":"integer","double_field":"double"},
    documents: [
      ["doc-1",{"text_field":"foo bar","integer_field":1,"double_field":3.5,"date_field":"2010-03-06T14:15:00","keyword_field":"foo bar"}],
      ["doc-42",{"text_field":"foo baz","integer_field":2,"double_field":18.9,"date_field":"2018-03-28T20:30:00","keyword_field":"foo baz"}],
    ],
    cases: [
      { name: "KQL match all queries", checks: [
        [{"query":""},{"hits.total":2}],
        [{"query":"*"},{"hits.total":2}],
        [{"query":"*:*"},{"hits.total":2}],
      ] },
      { name: "KQL match term queries (no field specified)", checks: [
        [{"query":"bar"},{"hits.total":1,"hits.hits.0._id":"doc-1"}],
        [{"query":"foo bar"},{"hits.total":2,"hits.hits.0._id":"doc-1"}],
        [{"query":"doc-42"},{"hits.total":0}],
      ] },
      { name: "KQL match multiple terms queries (no field specified)", checks: [
        [{"query":"foo bar"},{"hits.total":2}],
        [{"query":"(foo bar)"},{"hits.total":2}],
      ] },
      { name: "KQL match phrase queries (no field specified)", checks: [
        [{"query":"\"foo bar\""},{"hits.total":1,"hits.hits.0._id":"doc-1"}],
      ] },
      { name: "KQL match number queries (no field specified)", checks: [
        [{"query":"2"},{"hits.total":1,"hits.hits.0._id":"doc-42"}],
        [{"query":"3.5"},{"hits.total":1,"hits.hits.0._id":"doc-1"}],
      ] },
      { name: "KQL match multiple terms queries (no matches)", checks: [
        [{"query":"no match"},{"hits.total":0}],
      ] },
      { name: "KQL boolean queries", checks: [
        [{"query":"text_field: foo AND integer_field > 1"},{"hits.total":1,"hits.hits.0._id":"doc-42"}],
        [{"query":"text_field: baz OR keyword_field: foo bar"},{"hits.total":2}],
        [{"query":"NOT text_field: baz"},{"hits.total":1,"hits.hits.0._id":"doc-1"}],
      ] },
    ],
  },
  { file: "20_kql_match_query.yml",
    mappings: {"date_field":"date","text_field":"text","keyword_field":"keyword","integer_field":"integer","double_field":"double"},
    documents: [
      ["doc-1",{"text_field":"foo bar","integer_field":1,"double_field":3.5,"date_field":"2010-03-06T14:15:00","keyword_field":"foo bar"}],
      ["doc-42",{"text_field":"foo baz","integer_field":2,"double_field":18.9,"date_field":"2018-03-28T20:30:00","keyword_field":"foo baz"}],
    ],
    cases: [
      { name: "KQL match term queries (text field)", checks: [
        [{"query":"text_field:bar"},{"hits.total":1,"hits.hits.0._id":"doc-1"}],
        [{"query":"text_field: Bar"},{"hits.total":1,"hits.hits.0._id":"doc-1"}],
        [{"query":"text_field: foo bar"},{"hits.total":2}],
        [{"query":"text_field: (foo bar)"},{"hits.total":2}],
        [{"query":"text_field: \"foo bar\""},{"hits.total":1,"hits.hits.0._id":"doc-1"}],
        [{"query":"text_field: bar*"},{"hits.total":1,"hits.hits.0._id":"doc-1"}],
        [{"query":"text_field: Bar*"},{"hits.total":1,"hits.hits.0._id":"doc-1"}],
      ] },
      { name: "KQL match term queries (integer field)", checks: [
        [{"query":"integer_field: foo"},{"error.type":"search_phase_execution_exception","error.root_cause.0.type":"query_shard_exception","error.root_cause.0.reason":"failed to create query: For input string: \"foo\"","error.root_cause.0.stack_trace":"Caused by: java.lang.NumberFormatException: For input string: \"foo\""},["error.root_cause.0.stack_trace"]],
        [{"query":"integer_field: 2"},{"hits.total":1,"hits.hits.0._id":"doc-42"}],
        [{"query":"integer_field: \"2\""},{"hits.total":1,"hits.hits.0._id":"doc-42"}],
      ] },
      { name: "KQL match term queries (double field)", checks: [
        [{"query":"double_field: foo"},{"error.type":"search_phase_execution_exception","error.root_cause.0.type":"query_shard_exception","error.root_cause.0.reason":"failed to create query: For input string: \"foo\"","error.root_cause.0.stack_trace":"Caused by: java.lang.NumberFormatException: For input string: \"foo\""},["error.root_cause.0.stack_trace"]],
        [{"query":"double_field: 18.9"},{"hits.total":1,"hits.hits.0._id":"doc-42"}],
        [{"query":"double_field: \"18.9\""},{"hits.total":1,"hits.hits.0._id":"doc-42"}],
      ] },
      { name: "KQL match term queries (keyword field)", checks: [
        [{"query":"keyword_field:foo bar"},{"hits.total":1,"hits.hits.0._id":"doc-1"}],
        [{"query":"keyword_field: Foo bar"},{"hits.total":0}],
        [{"query":"keyword_field: \"foo bar\""},{"hits.total":1,"hits.hits.0._id":"doc-1"}],
        [{"query":"keyword_field: foo ba*"},{"hits.total":2}],
        [{"query":"keyword_field: Foo ba*"},{"hits.total":0}],
      ] },
      { name: "KQL match term queries (date field)", checks: [
        [{"query":"date_field: foo"},{"error.type":"search_phase_execution_exception","error.root_cause.0.type":"parse_exception","error.root_cause.0.reason":"failed to parse date field [foo]"},["error.root_cause.0.reason"]],
        [{"query":"date_field: 2010-03-06"},{"hits.total":1,"hits.hits.0._id":"doc-1"}],
        [{"query":"date_field: now"},{"hits.total":0}],
        [{"query":"date_field: now/1d"},{"hits.total":0}],
      ] },
      { name: "KQL match term queries (search by id)", checks: [
        [{"query":"_id:doc-1"},{"hits.total":1,"hits.hits.0._id":"doc-1"}],
      ] },
    ],
  },
  { file: "30_kql_range_query.yml",
    mappings: {"date_field":"date","text_field":"text","keyword_field":"keyword","integer_field":"integer","double_field":"double"},
    documents: [
      ["doc-1",{"text_field":"bar","integer_field":1,"double_field":3.5,"date_field":"2010-03-06T14:15:00","keyword_field":"foo bar"}],
      ["doc-42",{"text_field":"baz","integer_field":2,"double_field":18.9,"date_field":"2018-03-28T20:30:00","keyword_field":"foo baz"}],
    ],
    cases: [
      { name: "KQL match term queries (text field)", checks: [
        [{"query":"text_field < baz"},{"hits.total":1,"hits.hits.0._id":"doc-1"}],
        [{"query":"text_field <= baz"},{"hits.total":2}],
        [{"query":"text_field > bar"},{"hits.total":1,"hits.hits.0._id":"doc-42"}],
        [{"query":"text_field >= bar"},{"hits.total":2}],
      ] },
      { name: "KQL match term queries (integer field)", checks: [
        [{"query":"integer_field < foo"},{"error.type":"search_phase_execution_exception","error.root_cause.0.type":"query_shard_exception","error.root_cause.0.reason":"failed to create query: For input string: \"foo\"","error.root_cause.0.stack_trace":"Caused by: java.lang.NumberFormatException: For input string: \"foo\""},["error.root_cause.0.stack_trace"]],
        [{"query":"integer_field >= 1"},{"hits.total":2}],
        [{"query":"integer_field > 1"},{"hits.total":1,"hits.hits.0._id":"doc-42"}],
        [{"query":"integer_field <= 2"},{"hits.total":2}],
        [{"query":"integer_field < 2"},{"hits.total":1,"hits.hits.0._id":"doc-1"}],
      ] },
      { name: "KQL match term queries (double field)", checks: [
        [{"query":"double_field < foo"},{"error.type":"search_phase_execution_exception","error.root_cause.0.type":"query_shard_exception","error.root_cause.0.reason":"failed to create query: For input string: \"foo\"","error.root_cause.0.stack_trace":"Caused by: java.lang.NumberFormatException: For input string: \"foo\""},["error.root_cause.0.stack_trace"]],
        [{"query":"double_field >= 3.5"},{"hits.total":2}],
        [{"query":"double_field > 3.5"},{"hits.total":1,"hits.hits.0._id":"doc-42"}],
        [{"query":"double_field <= 18.9"},{"hits.total":2}],
        [{"query":"double_field < 18.9"},{"hits.total":1,"hits.hits.0._id":"doc-1"}],
      ] },
      { name: "KQL match term queries (keyword field)", checks: [
        [{"query":"keyword_field < foo baz"},{"hits.total":1,"hits.hits.0._id":"doc-1"}],
        [{"query":"keyword_field <= foo baz"},{"hits.total":2}],
        [{"query":"keyword_field > foo bar"},{"hits.total":1,"hits.hits.0._id":"doc-42"}],
        [{"query":"keyword_field >= foo bar"},{"hits.total":2}],
      ] },
      { name: "KQL match term queries (date field)", checks: [
        [{"query":"date_field: foo"},{"error.type":"search_phase_execution_exception","error.root_cause.0.type":"parse_exception","error.root_cause.0.reason":"failed to parse date field [foo]"},["error.root_cause.0.reason"]],
        [{"query":"date_field < 2018-03-28"},{"hits.total":1,"hits.hits.0._id":"doc-1"}],
        [{"query":"date_field <= 2018-03-28"},{"hits.total":2}],
        [{"query":"date_field > 2010-03-06"},{"hits.total":1,"hits.hits.0._id":"doc-42"}],
        [{"query":"date_field >= 2010-03-06"},{"hits.total":2}],
        [{"query":"date_field < now"},{"hits.total":2}],
        [{"query":"date_field <= now"},{"hits.total":2}],
        [{"query":"date_field > now"},{"hits.total":0}],
        [{"query":"date_field >= now"},{"hits.total":0}],
      ] },
    ],
  },
  { file: "40_kql_exist_query.yml",
    mappings: {"date_field":"date","text_field":"text","keyword_field":"keyword","integer_field":"integer","double_field":"double"},
    documents: [
      ["doc-1",{"text_field":"foo bar","integer_field":1,"double_field":3.5,"date_field":"2010-03-06T14:15:00","keyword_field":"foo bar"}],
      ["doc-42",{"another_field":"foo"}],
    ],
    cases: [
      { name: "KQL exists queries - Existing field", checks: [
        [{"query":"text_field:*"},{"hits.total":1,"hits.hits.0._id":"doc-1"}],
        [{"query":"integer_field:*"},{"hits.total":1,"hits.hits.0._id":"doc-1"}],
        [{"query":"double_field:*"},{"hits.total":1,"hits.hits.0._id":"doc-1"}],
        [{"query":"date_field:*"},{"hits.total":1,"hits.hits.0._id":"doc-1"}],
        [{"query":"keyword_field:*"},{"hits.total":1,"hits.hits.0._id":"doc-1"}],
        [{"query":"text_*:*"},{"hits.total":1,"hits.hits.0._id":"doc-1"}],
        [{"query":"*_field:*"},{"hits.total":2}],
      ] },
      { name: "KQL exists queries (existing field)", checks: [
        [{"query":"text_field:*"},{"hits.total":1,"hits.hits.0._id":"doc-1"}],
        [{"query":"integer_field:*"},{"hits.total":1,"hits.hits.0._id":"doc-1"}],
        [{"query":"double_field:*"},{"hits.total":1,"hits.hits.0._id":"doc-1"}],
        [{"query":"date_field:*"},{"hits.total":1,"hits.hits.0._id":"doc-1"}],
        [{"query":"keyword_field:*"},{"hits.total":1,"hits.hits.0._id":"doc-1"}],
      ] },
      { name: "KQL exists queries (non-existing field)", checks: [
        [{"query":"non_existing_field:*"},{"hits.total":0}],
      ] },
    ],
  },
];
