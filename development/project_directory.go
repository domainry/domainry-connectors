package development

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

func fixtureUser(p projectData, i int) fields {
	person := p.Objects[i%len(p.Objects)].Name
	if p.current(p.Objects[0]) {
		person = "Member"
	}
	return fields{"id": i + 1, "fullname": fmt.Sprintf("%s %d", person, i+1), "firstname": person, "lastname": strconv.Itoa(i + 1), "username": fmt.Sprintf("student%d", i+1), "email": fmt.Sprintf("demo%d@example.invalid", i+1)}
}
func (s *state) directory(p projectData, op string, in fields) (fields, error) {
	rows := []fields{}
	query := textField(in, "query")
	f := p.Objects[0]
	switch s.Pair {
	case "lms/moodle", "lms/talentlms":
		talent := s.Pair == "lms/talentlms"
		cid := textField(in, "course_id")
		if op == "list_enrolled_users" && cid == "" {
			return nil, denied
		}
		courses := []fields{}
		for i := 0; i < p.count(); i++ {
			id := strconv.Itoa(i + 1)
			course := fields{"id": i + 1, "fullname": p.label(i), "shortname": f.Key + id}
			if talent {
				course = fields{"id": id, "name": p.label(i), "code": f.Key + id}
			}
			courses = append(courses, course)
			user := fixtureUser(p, i)
			if talent {
				user = fields{"id": id, "first_name": user["firstname"], "last_name": user["lastname"], "login": user["username"], "email": user["email"]}
			}
			if op == "list_enrolled_users" && cid != id && !(cid == "1" && i == 1) {
				continue
			}
			match := true
			criteria, _ := in["criteria"].([]any)
			for _, v := range criteria {
				c, _ := v.(fields)
				key := textField(c, "key")
				value := textField(c, "value")
				if key == "" || value == "" {
					return nil, denied
				}
				if val, ok := user[key]; !ok || !matches(fmt.Sprint(val), value) {
					match = false
				}
			}
			if match {
				rows = append(rows, user)
			}
		}
		if op == "list_courses" {
			return fields{"items": courses}, nil
		}
		if op == "search_users" {
			return fields{"users": rows}, nil
		}
		if talent {
			for _, course := range courses {
				if course["id"] == cid {
					course["users"] = rows
					return fields{"items": rows, "course": course}, nil
				}
			}
		}
		return fields{"items": rows}, nil
	case "ads_audience/meta_ads":
		for i := 0; i < p.count(); i++ {
			row := fields{"id": strconv.Itoa(100 + i), "name": p.label(i), "subtype": "CUSTOM", "approximate_count_lower_bound": 100 * (i + 1), "approximate_count_upper_bound": 100 * (i + 2)}
			if keys := textField(in, "fields"); keys != "" {
				projection := fields{"id": row["id"]}
				for _, k := range strings.Split(keys, ",") {
					key := strings.TrimSpace(k)
					if val, yes := row[key]; yes {
						projection[key] = val
					}
				}
				row = projection
			}
			rows = append(rows, row)
		}
		page, next, e := pageRows(rows, in)
		return fields{"data": page, "paging": fields{"cursors": fields{"after": next}}}, e
	case "help_center/gitbook":
		if op == "search_articles" && query == "" {
			return nil, denied
		}
		if op == "list_collections" {
			return fields{"items": []fields{{"id": p.Key, "title": f.Name}}}, nil
		}
		for i := 0; i < p.count(); i++ {
			id := "article_" + strconv.Itoa(i+1)
			a := fields{"id": id, "title": p.label(i), "collectionId": p.Key, "description": f.Name, "updatedAt": stampAt(s.Clock), "path": f.Key + "/" + id}
			if op == "get_article" && textField(in, "article_id") == id {
				return a, nil
			}
			if matches(p.label(i), query) && withinWindow(in, s.Clock, "updated_since", "") {
				rows = append(rows, a)
			}
		}
		if op == "get_article" {
			return nil, denied
		}
		page, next, e := pageRows(rows, in)
		return fields{"items": page, "next": fields{"cursor": next}}, e
	case "marketplace/etsy":
		for i := 0; i < p.count(); i++ {
			listing := fields{"listing_id": 100 + i, "shop_id": 2026, "title": p.label(i), "quantity": 3, "price": fields{"amount": 1000 * (i + 1), "divisor": 100, "currency_code": "USD"}}
			if op == "list_listings" {
				rows = append(rows, listing)
				continue
			}
			created := s.Clock - int64(i*86400)
			if created < int64(num(in, "min_created", 0)) || created > int64(num(in, "max_created", 2147483647)) {
				continue
			}
			rows = append(rows, fields{"receipt_id": 200 + i, "shop_id": 2026, "create_timestamp": created, "is_paid": true, "transactions": []fields{{"listing_id": 100 + i, "quantity": 1, "title": p.label(i)}}})
		}
		page, _, err := pageRows(rows, in)
		return fields{"count": len(rows), "results": page}, err
	default:
		return s.feedback(p, op, in)
	}
}
func withinWindow(in fields, ts int64, lower, upper string) bool {
	for _, key := range []string{lower, upper} {
		v := textField(in, key)
		if key == "" || v == "" {
			continue
		}
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			t, e := time.Parse(time.RFC3339, v)
			if e != nil {
				return false
			}
			n = t.Unix()
		}
		if key == lower && ts < n || key == upper && ts > n {
			return false
		}
	}
	return true
}

func (s *state) feedback(p projectData, op string, in fields) (fields, error) {
	obj := p.Objects[0]
	id := textField(in, "form_id")
	if p.external != "" && (id == "" || id == p.facts.Record) {
		id = p.external
	}
	if id == "" {
		id = obj.Key
	}
	questions := []fields{}
	keys := []string{}
	for k := range obj.Fields {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	if len(keys) == 0 {
		keys = []string{"title"}
	}
	for _, key := range keys {
		questions = append(questions, fields{"id": key, "ref": key, "type": "short_text", "title": key})
	}
	trust := s.Pair == "customer_feedback/trustpilot"
	survey := s.Pair == "customer_feedback/surveymonkey"
	label := obj.Name
	if p.current(obj) {
		label = p.label(0)
	}
	if op == "get_form" {
		if trust {
			return fields{"id": p.Key, "displayName": obj.Name, "score": fields{"trustScore": 4.5}}, nil
		}
		if survey {
			return fields{"id": id, "title": label, "pages": []fields{{"id": "1", "questions": questions}}}, nil
		}
		return fields{"id": id, "title": label, "fields": questions}, nil
	}
	rows := []fields{}
	for i := 0; i < p.count(); i++ {
		ts := s.Clock - int64(i*86400)
		if !withinWindow(in, ts, "since", "until") {
			continue
		}
		key := strconv.Itoa(i + 1)
		row := p.row(obj, i)
		answers, questions := []fields{}, []fields{}
		for _, k := range keys {
			if row[k] == nil {
				continue
			}
			value := fmt.Sprint(row[k])
			answers = append(answers, fields{"type": "text", "text": value, "field": fields{"id": k, "ref": k}})
			questions = append(questions, fields{"id": k, "answers": []fields{{"text": value}}})
		}
		switch {
		case trust:
			rows = append(rows, fields{"id": key, "stars": 5 - i%2, "text": p.label(i), "createdAt": stampAt(ts), "businessUnit": fields{"id": p.Key}})
		case survey:
			rows = append(rows, fields{"id": key, "survey_id": id, "response_status": "completed", "date_modified": stampAt(ts), "pages": []fields{{"id": "1", "questions": questions}}})
		default:
			completed := i != 1
			if v, ok := in["completed"].(bool); ok && v != completed {
				continue
			}
			item := fields{"response_id": key, "token": key, "landed_at": stampAt(ts), "answers": answers}
			if completed {
				item["submitted_at"] = stampAt(ts)
			}
			rows = append(rows, item)
		}
	}
	if s.Pair == "customer_feedback/typeform" && in["completed"] != false {
		for _, evt := range s.Events {
			var body fields
			if json.Unmarshal(evt.Body, &body) != nil {
				continue
			}
			form := objectField(body, "form_response")
			if form == nil || textField(form, "form_id") != id {
				continue
			}
			t, e := time.Parse(time.RFC3339, textField(form, "submitted_at"))
			if e != nil || !withinWindow(in, t.Unix(), "since", "until") {
				continue
			}
			form["response_id"] = form["token"]
			rows = append([]fields{form}, rows...)
		}
	}
	page, next, err := pageRows(rows, in)
	if trust {
		return fields{"reviews": page, "links": []fields{}, "next": next}, err
	}
	if survey {
		return fields{"data": page, "total": len(rows), "links": fields{"next": next}}, err
	}
	return fields{"items": page, "total_items": len(rows), "page_count": (len(rows) + max(1, num(in, "page_size", 100)) - 1) / max(1, num(in, "page_size", 100)), "next": next}, err
}
