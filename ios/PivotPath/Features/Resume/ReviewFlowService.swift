// ReviewFlowService.swift — ReviewFlowV71View 的后端选择（v7.1 r38）
//
// 普通线：/api/resume/*（行为零改动）
// 学生线：/api/student/resume/v2/*（独立服务/表/额度；复用同一套 ReviewFlow UI）
import Foundation

enum ReviewFlowService: String {
    case standard
    case student

    var isStudent: Bool { self == .student }
}
